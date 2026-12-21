package main

import (
	"fmt"
	"net/netip"
	"slices"

	"golang.org/x/sync/errgroup"
)

const oracleShape = "VM.Standard.A1.Flex"
const oracleGateway = "cloud-internet"
const oracleTags = `{"cloud-charm":"managed"}`

type oracleResource struct {
	ID          string            `json:"id"`
	Compartment string            `json:"compartment-id"`
	Name        string            `json:"display-name"`
	State       string            `json:"lifecycle-state"`
	Tags        map[string]string `json:"freeform-tags"`
	VCN         string            `json:"vcn-id"`
	CIDR        string            `json:"cidr-block"`
	Enabled     bool              `json:"is-enabled"`
	Private     *bool             `json:"prohibit-public-ip-on-vnic"`
	Routes      string            `json:"default-route-table-id"`
	Lists       []string          `json:"security-list-ids"`
	Security    string            `json:"default-security-list-id"`
}

type oracleInstance struct {
	oracleResource
	Domain string `json:"availability-domain"`
	Shape  string `json:"shape"`
	Image  string `json:"image-id"`
	Size   struct {
		CPUs   float64 `json:"ocpus"`
		Memory float64 `json:"memory-in-gbs"`
	} `json:"shape-config"`
}

type oracleVolume struct {
	oracleResource
	Domain   string `json:"availability-domain"`
	Size     int    `json:"size-in-gbs"`
	VPUs     *int   `json:"vpus-per-gb"`
	AutoTune *bool  `json:"is-auto-tune-enabled"`
	Policies []any  `json:"autotune-policies"`
}

type oracleInventory struct {
	size                 oracleSize
	vcn, gateway, subnet oracleResource
	vm                   oracleInstance
	ip                   string
	eligibleDomains      map[oracleSize][]string
	vcns, storage        int
	storageByDomain      map[string]int
	boots                []oracleVolume
	otherA1              bool
}

// A display name is not ownership. Never adopt an untagged namesake, a
// duplicate, or a resource that belongs to another network or compartment.
func managedOracleResource(found *oracleResource, item oracleResource, name, root string) error {
	if item.Name != name {
		return nil
	}
	if item.Compartment != root || item.Tags["cloud-charm"] != "managed" || found.ID != "" || item.ID == "" {
		return fmt.Errorf("ambiguous or unmanaged Oracle resource %q; resolve the name conflict in OCI", name)
	}
	*found = item
	return nil
}

// OCI settings use a tenancy-scoped key, not the browser user, CLI profile
// or a Google account. Keep transient credentials and infrastructure out of JSON.
func (cfg *config) selectOracle(c oracleClient) {
	cfg.Account = c.account()
	cfg.Project = ""
	cfg.Repo = cfg.repoFor(cfg.Account)
	cfg.setRegion(cfg.Account, c.region)
}

func (s oracleInventory) cloudState(c oracleClient) cloudState {
	return cloudState{
		Account: c.account(), VMExists: s.vm.ID != "", StaticIP: s.ip,
		Instance: instanceInfo{ID: s.vm.ID, Status: s.vm.State, MachineType: s.vm.Shape},
	}
}

func (c oracleClient) discover() (oracleInventory, error) {
	s := oracleInventory{storageByDomain: make(map[string]int)}
	var children []oracleResource
	if err := c.call(&children, "iam", "compartment", "list", "--compartment-id", c.tenancy, "--compartment-id-in-subtree", "true", "--access-level", "ANY"); err != nil {
		return s, err
	}
	compartments := []string{c.tenancy}
	for _, child := range children {
		if child.State == "DELETED" {
			continue
		}
		if child.ID == "" || child.State != "ACTIVE" || slices.Contains(compartments, child.ID) {
			return s, fmt.Errorf("cannot verify all OCI compartments")
		}
		compartments = append(compartments, child.ID)
	}
	for _, id := range compartments {
		if err := c.readCompute(id, &s); err != nil {
			return s, err
		}
		for _, kind := range []string{"volume", "boot-volume"} {
			var volumes []oracleVolume
			if err := c.call(&volumes, "bv", kind, "list", "--compartment-id", id); err != nil {
				return s, err
			}
			for _, disk := range volumes {
				if disk.State == "TERMINATED" {
					continue
				}
				if disk.ID == "" || disk.Compartment != id || !slices.Contains(c.domains, disk.Domain) || disk.Size <= 0 || disk.Size > 200 || disk.State != "AVAILABLE" {
					return s, fmt.Errorf("cannot verify Always Free %s inventory; check sizes and status in OCI", kind)
				}
				s.storage += disk.Size
				s.storageByDomain[disk.Domain] += disk.Size
				if kind == "boot-volume" {
					s.boots = append(s.boots, disk)
				}
			}
		}
	}
	return c.readEndpoints(s)
}

// Friend servers connects to an existing root-compartment VM. It allocates
// no OCI resources, so it needs neither tenancy-wide storage nor quota scans.
func (c oracleClient) discoverHost() (oracleInventory, error) {
	var s oracleInventory
	if err := c.readCompute(c.tenancy, &s); err != nil {
		return s, err
	}
	if s.vm.State != "RUNNING" {
		return s, nil
	}
	return c.readEndpoints(s)
}

func (c oracleClient) readCompute(id string, s *oracleInventory) error {
	var vcns []oracleResource
	var instances []oracleInstance
	var reads errgroup.Group
	reads.Go(func() error { return c.call(&vcns, "network", "vcn", "list", "--compartment-id", id) })
	reads.Go(func() error { return c.call(&instances, "compute", "instance", "list", "--compartment-id", id) })
	if err := reads.Wait(); err != nil {
		return err
	}
	for _, v := range vcns {
		if v.State == "TERMINATED" {
			continue
		}
		if v.State != "AVAILABLE" || v.Compartment != id || v.ID == "" {
			return fmt.Errorf("OCI network inventory is incomplete or changing; retry later")
		}
		s.vcns++
		if id == c.tenancy {
			if err := managedOracleResource(&s.vcn, v, networkName, id); err != nil {
				return err
			}
		}
	}
	for _, vm := range instances {
		if vm.State == "TERMINATED" {
			continue
		}
		if vm.ID == "" || vm.Compartment != id || vm.Shape == "" || !slices.Contains(c.domains, vm.Domain) || (vm.State != "RUNNING" && vm.State != "STOPPED") {
			return fmt.Errorf("OCI instance inventory is incomplete or changing; retry later")
		}
		if id == c.tenancy && vm.Name == vmName {
			if err := managedOracleResource(&s.vm.oracleResource, vm.oracleResource, vmName, id); err != nil {
				return err
			}
			s.vm = vm
		} else if vm.Shape == oracleShape {
			s.otherA1 = true
		}
	}
	return nil
}

func (c oracleClient) readEndpoints(s oracleInventory) (oracleInventory, error) {
	var reads errgroup.Group
	if s.vcn.ID != "" {
		for _, part := range []struct {
			kind, name string
			dest       *oracleResource
		}{
			{"internet-gateway", oracleGateway, &s.gateway}, {"subnet", subnetName, &s.subnet},
		} {
			reads.Go(func() error {
				var items []oracleResource
				if err := c.call(&items, "network", part.kind, "list", "--compartment-id", c.tenancy, "--vcn-id", s.vcn.ID); err != nil {
					return err
				}
				for _, item := range items {
					if item.State == "TERMINATED" {
						continue
					}
					if item.VCN != s.vcn.ID || item.State != "AVAILABLE" || item.Name != part.name {
						return fmt.Errorf("unexpected %s in managed Oracle network", part.kind)
					}
					if err := managedOracleResource(part.dest, item, part.name, c.tenancy); err != nil {
						return err
					}
				}
				return nil
			})
		}
	}
	var nics []struct {
		Subnet  string `json:"subnet-id"`
		Primary bool   `json:"is-primary"`
		IP      string `json:"public-ip"`
	}
	if s.vm.ID != "" {
		reads.Go(func() error { return c.checkPlatform(s.vm) })
		reads.Go(func() error {
			return c.call(&nics, "compute", "instance", "list-vnics", "--compartment-id", c.tenancy, "--instance-id", s.vm.ID)
		})
	}
	if err := reads.Wait(); err != nil {
		return s, err
	}
	if s.vcn.ID != "" && (s.vcn.CIDR != oracleCIDR || s.vcn.Routes == "" || s.vcn.Security == "") {
		return s, fmt.Errorf("unexpected managed VCN configuration; check subnet and default rules in OCI")
	}
	if s.gateway.ID != "" && !s.gateway.Enabled {
		return s, fmt.Errorf("managed Oracle internet gateway is disabled")
	}
	if s.subnet.ID != "" && (s.subnet.CIDR != oracleSubnet || s.subnet.Private == nil || *s.subnet.Private || s.gateway.ID == "") {
		return s, fmt.Errorf("cannot verify managed public subnet and gateway; check networking in OCI")
	}
	if s.vm.ID != "" {
		if len(nics) != 1 || !nics[0].Primary || s.subnet.ID == "" || nics[0].Subnet != s.subnet.ID {
			return s, fmt.Errorf("cannot verify managed Oracle instance network")
		}
		ip, err := netip.ParseAddr(nics[0].IP)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return s, fmt.Errorf("managed Oracle instance needs a public IPv4 address")
		}
		s.ip = ip.String()
	}
	return s, nil
}

func (c oracleClient) checkPlatform(vm oracleInstance) error {
	c.size = vm.a1Size()
	cpus, memory := c.resources()
	if vm.Shape != oracleShape || vm.Size.CPUs != float64(cpus) || vm.Size.Memory != float64(memory) || vm.Image == "" {
		return fmt.Errorf("expected an A1 VM with 1 OCPU / 6 GB, 2 OCPUs / 12 GB or 4 OCPUs / 24 GB")
	}
	var image oracleImage
	if err := c.call(&image, "compute", "image", "get", "--image-id", vm.Image); err != nil {
		return err
	}
	if image.ID != vm.Image || !image.eligible() {
		return fmt.Errorf("cannot verify the managed VM's Ubuntu ARM64 platform image")
	}
	return nil
}
