package main

import (
	"fmt"
	"sync"
)

const (
	oracleDisk = 200
	oracleVPUs = 10 // Balanced; no higher performance or automatic tuning.
)

func (c oracleClient) resources() (cpus, memory int) {
	if c.enhanced {
		return 4, 24
	}
	return 2, 12
}

// Discovery can adopt a supported external resize. Mutations must still
// match the configuration that was displayed before the action.
func (c oracleClient) preflight() (oracleInventory, error) {
	s, err := c.inspect()
	if err == nil && s.vm.ID != "" && s.enhanced != c.enhanced {
		return s, fmt.Errorf("Oracle server size changed; refresh before continuing")
	}
	return s, err
}

func (c oracleClient) inspect() (oracleInventory, error) {
	if !tenancyID.MatchString(c.tenancy) || len(c.domains) == 0 || c.region == "" || c.region == "ap-chuncheon-1" {
		return oracleInventory{}, fmt.Errorf("cannot establish Always Free A1 eligibility in this tenancy and region")
	}
	if _, err := c.homeRegion(); err != nil {
		return oracleInventory{}, err
	}
	s, err := c.discover()
	if err != nil {
		return s, err
	}
	if s.otherA1 {
		return s, fmt.Errorf("another A1 instance shares the free pool; use a tenancy without other A1 instances")
	}
	if s.vcns > 2 || (s.vcn.ID == "" && s.vcns >= 2) {
		return s, fmt.Errorf("no room for the managed VCN within the Always Free limit of two")
	}
	storage := s.storage
	if s.vm.ID == "" {
		storage += oracleDisk
	}
	if storage > 200 {
		return s, fmt.Errorf("boot and block storage would total %d GB; Always Free allows 200 GB", storage)
	}
	if s.vm.ID != "" {
		c.enhanced = s.vm.Size.CPUs == 4
		cpus, memory := c.resources()
		if s.vm.Shape != oracleShape || s.vm.Size.CPUs != float64(cpus) || s.vm.Size.Memory != float64(memory) || s.vm.Image == "" {
			return s, fmt.Errorf("expected an A1 VM with 2 OCPUs / 12 GB or 4 OCPUs / 24 GB")
		}
		var image oracleImage
		if err := c.call(&image, "compute", "image", "get", "--image-id", s.vm.Image); err != nil {
			return s, err
		}
		if image.ID != s.vm.Image || !image.eligible() {
			return s, fmt.Errorf("cannot verify the managed VM's Ubuntu ARM64 platform image")
		}
		if err := c.checkBoot(s); err != nil {
			return s, err
		}
	}
	s.enhanced = c.enhanced
	s.eligibleDomains, err = c.quotaDomains(s)
	return s, err
}

func (c oracleClient) checkBoot(s oracleInventory) error {
	var attachments []struct {
		Volume string `json:"boot-volume-id"`
		VM     string `json:"instance-id"`
		State  string `json:"lifecycle-state"`
	}
	if err := c.call(&attachments, "compute", "boot-volume-attachment", "list", "--availability-domain", s.vm.Domain, "--compartment-id", c.tenancy, "--instance-id", s.vm.ID); err != nil {
		return err
	}
	if len(attachments) == 1 && attachments[0].VM == s.vm.ID && attachments[0].State == "ATTACHED" {
		for _, b := range s.boots {
			if b.ID == attachments[0].Volume && b.Domain == s.vm.Domain && b.Compartment == c.tenancy && b.Size == oracleDisk && b.VPUs != nil && *b.VPUs == oracleVPUs &&
				b.AutoTune != nil && !*b.AutoTune && len(b.Policies) == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("cannot verify a single managed %d GB Balanced boot volume; inspect attachments in OCI", oracleDisk)
}

// Reconcile OCI's service-side usage with the inventory. Missing availability
// is not unlimited quota. Only AD-scoped limits accept --availability-domain.
func (c oracleClient) quotaFits(service, limit, ad string, used, extra int) (bool, error) {
	args := []string{"limits", "resource-availability", "get", "--compartment-id", c.tenancy, "--service-name", service, "--limit-name", limit}
	if ad != "" {
		args = append(args, "--availability-domain", ad)
	}
	var q struct {
		Used       *int     `json:"used"`
		Available  *int     `json:"available"`
		Fractional *float64 `json:"fractional-usage"`
		Remaining  *float64 `json:"fractional-availability"`
		Effective  *float64 `json:"effective-quota-value"`
	}
	if err := c.call(&q, args...); err != nil {
		return false, fmt.Errorf("verify %s: %w", limit, err)
	}
	if q.Used == nil || q.Available == nil || *q.Available < 0 || *q.Used != used || (q.Fractional != nil && *q.Fractional != float64(used)) {
		return false, fmt.Errorf("cannot reconcile %s with inventory; check OCI Limits, Quotas and Usage", limit)
	}
	return *q.Available >= extra && (q.Remaining == nil || *q.Remaining >= float64(extra)) && (q.Effective == nil || *q.Effective >= float64(used+extra)), nil
}

func (c oracleClient) quotaDomains(s oracleInventory) ([]string, error) {
	// Limits can lag network inventory after creation. Reusing the managed
	// VCN consumes no additional quota; inspect still caps the VCN count.
	if s.vcn.ID == "" {
		fits, err := c.quotaFits("vcn", "vcn-count", "", s.vcns, 1)
		if err != nil {
			return nil, err
		}
		if !fits {
			return nil, fmt.Errorf("insufficient regional VCN quota; check OCI networking limits")
		}
	}
	targetCPUs, targetMemory := c.resources()
	var selected []string
	for _, ad := range c.domains {
		cores, memory, disk := 0, 0, oracleDisk
		if s.vm.ID != "" {
			disk = 0
			if ad == s.vm.Domain {
				cores, memory = targetCPUs, targetMemory
			}
		}
		// Overlap independent CLI calls, bounded to one domain at a time.
		var wg sync.WaitGroup
		var storageOK, cpuOK, memoryOK bool
		var storageErr, cpuErr, memoryErr error
		wg.Go(func() {
			storageOK, storageErr = c.quotaFits("block-storage", "total-storage-gb", ad, s.storageByDomain[ad], disk)
		})
		wg.Go(func() {
			cpuOK, cpuErr = c.quotaFits("compute", "standard-a1-core-count", ad, cores, targetCPUs-cores)
		})
		wg.Go(func() {
			memoryOK, memoryErr = c.quotaFits("compute", "standard-a1-memory-count", ad, memory, targetMemory-memory)
		})
		wg.Wait()
		for _, err := range []error{storageErr, cpuErr, memoryErr} {
			if err != nil {
				return nil, err
			}
		}
		if (s.vm.ID == "" || ad == s.vm.Domain) && storageOK && cpuOK && memoryOK {
			selected = append(selected, ad)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no home availability domain has enough quota; check OCI A1 and block storage limits")
	}
	return selected, nil
}
