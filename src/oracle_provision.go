package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

type oracleProvider struct {
	oracleClient
	instanceID, ip string
}

func (p oracleProvider) infrastructure(s cloudState) provisionPlan {
	return provisionPlan{{Name: stepNetwork, Ready: s.VMExists}, {Name: stepVM, Ready: s.VMExists}}
}

func (p oracleProvider) runInfrastructureStep(name stepName, cfg config, _ string) (config, string, commandResult, error) {
	var r commandResult
	if cfg.Account != p.account() || cfg.region() != p.region {
		return cfg, "", r, fmt.Errorf("Oracle session changed; sign in again")
	}
	s, err := p.preflight()
	if err != nil {
		return cfg, "", r, err
	}
	switch name {
	case stepNetwork:
		return cfg, p.region, r, p.ensureNetwork(s)
	case stepVM:
		if s.vm.ID == "" {
			if s.subnet.ID == "" || s.gateway.ID == "" {
				return cfg, "", r, fmt.Errorf("managed subnet or internet gateway missing; refresh setup")
			}
			id, err := p.launchAvailable(s)
			if err != nil {
				return cfg, "", r, err
			}
			s, err = p.preflight()
			if err != nil {
				return cfg, "", r, err
			}
			if s.vm.ID != id {
				return cfg, "", r, fmt.Errorf("cannot verify newly launched instance; refresh before retrying")
			}
		}
		if s.vm.State != "RUNNING" {
			return cfg, "", r, fmt.Errorf("start the managed server before setup")
		}
		p.instanceID, p.ip = s.vm.ID, s.ip
		cfg.provider = p
		return cfg, s.vm.Domain + " · " + s.ip, r, nil
	default:
		return cfg, "", r, fmt.Errorf("unknown Oracle step %q", name)
	}
}

const oracleCIDR = "10.0.0.0/16"
const oracleSubnet = "10.0.0.0/24"

func (c oracleClient) ensureNetwork(s oracleInventory) error {
	create := func(kind, name string, resource *oracleResource, args ...string) error {
		if resource.ID != "" {
			return nil
		}
		args = append([]string{"network", kind, "create", "--compartment-id", c.tenancy, "--display-name", name, "--freeform-tags", oracleTags, "--wait-for-state", "AVAILABLE"}, args...)
		var result oracleResource
		if err := c.call(&result, args...); err != nil {
			return err
		}
		if result.Name != name || result.State != "AVAILABLE" {
			return fmt.Errorf("cannot verify created %s", kind)
		}
		return managedOracleResource(resource, result, name, c.tenancy)
	}
	if err := create("vcn", networkName, &s.vcn, "--cidr-block", oracleCIDR); err != nil {
		return err
	}
	if s.vcn.CIDR != oracleCIDR || s.vcn.Routes == "" || s.vcn.Security == "" {
		return fmt.Errorf("unexpected managed VCN configuration")
	}
	if err := create("internet-gateway", oracleGateway, &s.gateway, "--vcn-id", s.vcn.ID, "--is-enabled", "true"); err != nil {
		return err
	}
	if s.gateway.VCN != s.vcn.ID {
		return fmt.Errorf("internet gateway is not in managed VCN")
	}
	if s.subnet.ID != "" {
		if s.subnet.CIDR != oracleSubnet {
			return fmt.Errorf("unexpected managed subnet configuration")
		}
		return nil
	}
	// Only configure defaults on our dedicated VCN before creating its subnet.
	routes, err := json.Marshal([]map[string]string{{"destination": "0.0.0.0/0", "destinationType": "CIDR_BLOCK", "networkEntityId": s.gateway.ID}})
	if err != nil {
		return err
	}
	if err := c.call(nil, "network", "route-table", "update", "--rt-id", s.vcn.Routes, "--route-rules", string(routes), "--force", "--wait-for-state", "AVAILABLE"); err != nil {
		return err
	}
	var rules []string
	for _, port := range []int{22, 80, 443} {
		rules = append(rules, tcpProtocol.rule(port))
	}
	if err := c.call(nil, "network", "security-list", "update", "--security-list-id", s.vcn.Security, "--ingress-security-rules", "["+strings.Join(rules, ",")+"]", "--egress-security-rules", `[{"protocol":"all","destination":"0.0.0.0/0"}]`, "--force", "--wait-for-state", "AVAILABLE"); err != nil {
		return err
	}
	return create("subnet", subnetName, &s.subnet, "--vcn-id", s.vcn.ID, "--cidr-block", oracleSubnet, "--prohibit-public-ip-on-vnic", "false")
}

type oracleImage struct {
	oracleResource
	Owner   json.RawMessage `json:"compartment-id"`
	OS      string          `json:"operating-system"`
	Version string          `json:"operating-system-version"`
}

func (image oracleImage) eligible() bool {
	// OCI platform images have a null compartment. Custom image names are not trustworthy.
	return image.ID != "" && string(image.Owner) == "null" && image.State == "AVAILABLE" && image.OS == "Canonical Ubuntu" && image.Version == "24.04" && strings.HasPrefix(image.Name, "Canonical-Ubuntu-24.04-aarch64-")
}

func (c oracleClient) shapeConfig() string {
	cpus, memory := c.resources()
	return fmt.Sprintf(`{"ocpus":%d,"memoryInGBs":%d}`, cpus, memory)
}

func (c oracleClient) launch(subnetID, ad string) (string, error) {
	var images []oracleImage
	if err := c.call(&images, "compute", "image", "list", "--compartment-id", c.tenancy, "--shape", oracleShape, "--operating-system", "Canonical Ubuntu", "--operating-system-version", "24.04", "--lifecycle-state", "AVAILABLE", "--sort-by", "TIMECREATED", "--sort-order", "DESC"); err != nil {
		return "", err
	}
	for _, image := range images {
		if !image.eligible() {
			continue
		}
		key, err := c.ensureKey()
		if err != nil {
			return "", err
		}
		source, err := json.Marshal(map[string]any{"sourceType": "image", "imageId": image.ID, "bootVolumeSizeInGBs": oracleDisk, "bootVolumeVpusPerGB": oracleVPUs})
		if err != nil {
			return "", err
		}
		var vm oracleInstance
		err = c.call(&vm, "compute", "instance", "launch", "--compartment-id", c.tenancy, "--availability-domain", ad, "--display-name", vmName, "--freeform-tags", oracleTags, "--subnet-id", subnetID, "--assign-public-ip", "true", "--shape", oracleShape, "--shape-config", c.shapeConfig(), "--source-details", string(source), "--ssh-authorized-keys-file", key+".pub", "--wait-for-state", "RUNNING")
		if err != nil {
			return "", err
		}
		if vm.ID == "" || vm.Image != image.ID || vm.Compartment != c.tenancy {
			return "", fmt.Errorf("cannot verify OCI launch response; refresh inventory")
		}
		return vm.ID, nil
	}
	return "", fmt.Errorf("no compatible Ubuntu 24.04 ARM64 platform image in the home region")
}
