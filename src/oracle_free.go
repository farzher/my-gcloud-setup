package main

import (
	"fmt"
	"sync"
)

const (
	oracleDisk = 200
	oracleVPUs = 10 // Balanced; no higher performance or automatic tuning.
)

type oracleSize int

const (
	a1Standard oracleSize = iota
	a1Any
	a1AnyPAYG
	a1Enhanced
	a1Small
)

func (size oracleSize) candidates() []oracleSize {
	switch size {
	case a1AnyPAYG:
		return []oracleSize{a1Enhanced, a1Standard, a1Small}
	case a1Any:
		return []oracleSize{a1Standard, a1Small}
	}
	return []oracleSize{size}
}

func (size oracleSize) requiresConfirmation() bool {
	return size == a1Enhanced || size == a1AnyPAYG
}

func (vm oracleInstance) a1Size() oracleSize {
	switch vm.Size.CPUs {
	case 1:
		return a1Small
	case 4:
		return a1Enhanced
	default:
		return a1Standard // checkPlatform verifies both dimensions.
	}
}

func (c oracleClient) resources() (cpus, memory int) {
	switch c.size {
	case a1Small:
		return 1, 6
	case a1Standard:
		return 2, 12
	case a1Enhanced:
		return 4, 24
	default:
		panic("A1 resources require a concrete size")
	}
}

// Discovery can adopt a supported external resize. Mutations must still
// match the configuration that was displayed before the action.
func (c oracleClient) preflight() (oracleInventory, error) {
	s, err := c.inspect()
	if err == nil && s.vm.ID != "" && s.size != c.size {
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
		c.size = s.vm.a1Size()
		if err := c.checkBoot(s); err != nil {
			return s, err
		}
	}
	s.size = c.size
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
func (c oracleClient) quotaRoom(service, limit, ad string, used int) (float64, error) {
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
		return 0, fmt.Errorf("verify %s: %w", limit, err)
	}
	if q.Used == nil || q.Available == nil || *q.Available < 0 || *q.Used != used || (q.Fractional != nil && *q.Fractional != float64(used)) {
		return 0, fmt.Errorf("cannot reconcile %s with inventory; check OCI Limits, Quotas and Usage", limit)
	}
	room := float64(*q.Available)
	if q.Remaining != nil {
		room = min(room, *q.Remaining)
	}
	if q.Effective != nil {
		room = min(room, *q.Effective-float64(used))
	}
	return room, nil
}

func (c oracleClient) quotaDomains(s oracleInventory) (map[oracleSize][]string, error) {
	// Limits can lag network inventory after creation. Reusing the managed
	// VCN consumes no additional quota; inspect still caps the VCN count.
	if s.vcn.ID == "" {
		room, err := c.quotaRoom("vcn", "vcn-count", "", s.vcns)
		if err != nil {
			return nil, err
		}
		if room < 1 {
			return nil, fmt.Errorf("insufficient regional VCN quota; check OCI networking limits")
		}
	}
	selected := make(map[oracleSize][]string)
	sizes := c.size.candidates()
	for _, ad := range c.domains {
		cores, memory, disk := 0, 0, oracleDisk
		if s.vm.ID != "" {
			disk = 0
			if ad == s.vm.Domain {
				cores, memory = c.resources()
			}
		}
		// Overlap independent CLI calls, bounded to one domain at a time.
		var wg sync.WaitGroup
		var storageRoom, cpuRoom, memoryRoom float64
		var storageErr, cpuErr, memoryErr error
		wg.Go(func() {
			storageRoom, storageErr = c.quotaRoom("block-storage", "total-storage-gb", ad, s.storageByDomain[ad])
		})
		wg.Go(func() {
			cpuRoom, cpuErr = c.quotaRoom("compute", "standard-a1-core-count", ad, cores)
		})
		wg.Go(func() {
			memoryRoom, memoryErr = c.quotaRoom("compute", "standard-a1-memory-count", ad, memory)
		})
		wg.Wait()
		for _, err := range []error{storageErr, cpuErr, memoryErr} {
			if err != nil {
				return nil, err
			}
		}
		if (s.vm.ID != "" && ad != s.vm.Domain) || storageRoom < float64(disk) {
			continue
		}
		for _, size := range sizes {
			target := c
			target.size = size
			cpus, gb := target.resources()
			if cpuRoom >= float64(cpus-cores) && memoryRoom >= float64(gb-memory) {
				selected[size] = append(selected[size], ad)
			}
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no home availability domain has enough quota; check OCI A1 and block storage limits")
	}
	return selected, nil
}
