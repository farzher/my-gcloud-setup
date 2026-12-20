package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// Bound to the verified home region; never let CLI defaults select a region
// for resource operations. Keep raw OCI diagnostics out of the TUI.
type oracleClient struct {
	region, tenancy string
	enhanced        bool
	domains         []string
	run             func(time.Duration, string, ...string) (commandResult, error)
}

func (c oracleClient) account() string { return "oci:" + c.tenancy }

func (c oracleClient) call(out any, args ...string) error {
	return c.callWithETag(out, nil, args...)
}

func (c oracleClient) callWithETag(out any, etag *string, args ...string) error {
	if len(args) < 3 || (c.region == "" && strings.Join(args[:3], " ") != "iam region-subscription list") {
		return fmt.Errorf("missing Oracle region or operation")
	}
	op := strings.Join(args[:3], " ")
	list := args[2] == "list" || args[2] == "list-vnics"
	if list {
		args = append(args, "--all")
	}
	// Do not inherit filters, queries or launch options from ~/.oci/oci_cli_rc.
	args = append(args, "--cli-rc-file", os.DevNull)
	if c.region != "" {
		args = append(args, "--region", c.region)
	}
	args = append(args, "--profile", oracleProfile, "--auth", "api_key", "--output", "json")
	timeout := 60 * time.Second
	if !list && args[2] != "get" {
		timeout = 10 * time.Minute
	}
	r, err := c.run(timeout, "oci", args...)
	if err != nil || (list && r.Stderr != "") {
		if strings.Contains(r.Stderr, "NotAuthenticated") || strings.Contains(r.Stderr, "profile") {
			return fmt.Errorf("check the OCI API key and profile %s", oracleProfile)
		}
		if strings.Contains(r.Stderr, "Out of host capacity") {
			if op == "compute instance launch" {
				return errHostCapacity
			}
			return fmt.Errorf("OCI %s: out of host capacity; retry later", op)
		}
		return fmt.Errorf("OCI %s failed; check your API key, IAM permissions and service limits, then refresh", op)
	}
	if out == nil {
		return nil
	}
	// OCI CLI cli_util.render emits no output for a successful empty list.
	// Do not treat failures, diagnostics, null or malformed JSON as empty.
	if list && r.Stdout == "" && r.Stderr == "" {
		r.Stdout = `{"data":[]}`
	}
	var envelope struct {
		ETag string          `json:"etag"`
		Data json.RawMessage `json:"data"`
		Next string          `json:"opc-next-page"`
	}
	if json.Unmarshal([]byte(r.Stdout), &envelope) != nil || envelope.Next != "" || bytes.Equal(envelope.Data, []byte("null")) || json.Unmarshal(envelope.Data, out) != nil {
		return fmt.Errorf("incomplete OCI %s response; refresh before continuing", op)
	}
	if etag != nil {
		if envelope.ETag == "" {
			return fmt.Errorf("missing OCI %s ETag; refresh before continuing", op)
		}
		*etag = envelope.ETag
	}
	return nil
}

var tenancyID = regexp.MustCompile(`^ocid1\.tenancy\.oc1\.\.[a-z0-9]+$`)

func (c *oracleClient) identify() error {
	var ads []struct {
		Tenancy string `json:"compartment-id"`
		Name    string `json:"name"`
	}
	if err := c.call(&ads, "iam", "availability-domain", "list"); err != nil {
		return err
	}
	if len(ads) == 0 || !tenancyID.MatchString(ads[0].Tenancy) {
		return fmt.Errorf("cannot verify a commercial OCI tenancy and availability domains")
	}
	seen := map[string]bool{}
	for _, ad := range ads {
		if ad.Tenancy != ads[0].Tenancy || ad.Name == "" || seen[ad.Name] {
			return fmt.Errorf("inconsistent OCI availability domains")
		}
		seen[ad.Name] = true
		c.domains = append(c.domains, ad.Name)
	}
	c.tenancy = ads[0].Tenancy
	return nil
}
