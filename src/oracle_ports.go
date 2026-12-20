package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

type portProtocol struct {
	name, number string
}

var (
	tcpProtocol = portProtocol{"tcp", "6"}
	udpProtocol = portProtocol{"udp", "17"}
	portChoices = []struct {
		label     string
		protocols []portProtocol
	}{
		{"TCP", []portProtocol{tcpProtocol}},
		{"UDP", []portProtocol{udpProtocol}},
		{"TCP+UDP", []portProtocol{tcpProtocol, udpProtocol}},
	}
)

func (proto portProtocol) rule(port int) string {
	return fmt.Sprintf(`{"protocol":"%s","source":"0.0.0.0/0","%sOptions":{"destinationPortRange":{"min":%d,"max":%d}}}`, proto.number, proto.name, port, port)
}

func (p oracleProvider) setPort(cfg config, port int, protocols []portProtocol, closing bool) error {
	if closing && slices.Contains(protocols, tcpProtocol) && (port == 22 || port == 80 || port == 443) {
		return fmt.Errorf("TCP ports 22, 80 and 443 are required for SSH and web access")
	}
	s, err := p.currentInventory(cfg)
	if err != nil {
		return err
	}
	if s.vm.State != "RUNNING" {
		return fmt.Errorf("start the server before changing ports")
	}
	if !slices.Contains(s.subnet.Lists, s.vcn.Security) {
		return fmt.Errorf("managed subnet does not use the default security list")
	}
	if err := p.setIngress(s.vcn.Security, port, protocols, closing); err != nil {
		return err
	}
	var names []string
	for _, proto := range protocols {
		names = append(names, proto.name)
	}
	action := `iptables -C INPUT "$@" 2>/dev/null || iptables -I INPUT "$@"`
	if closing {
		action = `while iptables -C INPUT "$@" 2>/dev/null; do iptables -D INPUT "$@"; done`
	}
	cmd := fmt.Sprintf(`sudo -n sh -ec 'for proto in %s; do
  set -- -p "$proto" --dport %d -j ACCEPT
  %s
done
netfilter-persistent save'`, strings.Join(names, " "), port, action)
	if _, err := p.runSSH(cfg, time.Minute, cmd); err != nil {
		return fmt.Errorf("OCI rule update for port %d succeeded, but Ubuntu firewall setup failed; check SSH and retry", port)
	}
	return nil
}

func (c oracleClient) setIngress(id string, port int, protocols []portProtocol, closing bool) error {
	// OCI replaces all ingress rules. Preserve other rules and reject concurrent edits.
	var list struct {
		Rules []map[string]any `json:"ingress-security-rules"`
	}
	var etag string
	if err := c.callWithETag(&list, &etag, "network", "security-list", "get", "--security-list-id", id); err != nil {
		return err
	}
	if list.Rules == nil {
		return fmt.Errorf("cannot read Oracle ingress rules")
	}
	var rules []string
	allowed := make(map[portProtocol]bool)
ingress:
	for _, rule := range list.Rules {
		oracleRuleKeys(rule)
		for _, proto := range protocols {
			if rule["source"] != "0.0.0.0/0" || rule["protocol"] != proto.number || rule["isStateless"] == true {
				continue
			}
			options, _ := rule[proto.name+"Options"].(map[string]any)
			dst, _ := options["destinationPortRange"].(map[string]any)
			if options["sourcePortRange"] == nil && dst["min"] == float64(port) && dst["max"] == float64(port) {
				if closing {
					continue ingress
				}
				allowed[proto] = true
			}
		}
		data, err := json.Marshal(rule)
		if err != nil {
			return err
		}
		rules = append(rules, string(data))
	}
	for _, proto := range protocols {
		if !closing && !allowed[proto] {
			rules = append(rules, proto.rule(port))
		}
	}
	if len(rules) == len(list.Rules) {
		return nil
	}
	return c.call(nil, "network", "security-list", "update", "--security-list-id", id, "--if-match", etag, "--ingress-security-rules", "["+strings.Join(rules, ",")+"]", "--force", "--wait-for-state", "AVAILABLE")
}

// The CLI prints kebab-case keys but accepts camelCase for complex input.
var oracleKeyBreak = regexp.MustCompile(`-[a-z]`)

func oracleRuleKeys(rule map[string]any) {
	for key, value := range rule {
		if nested, ok := value.(map[string]any); ok {
			oracleRuleKeys(nested)
		}
		name := oracleKeyBreak.ReplaceAllStringFunc(key, func(s string) string { return strings.ToUpper(s[1:]) })
		if name != key {
			delete(rule, key)
			rule[name] = value
		}
	}
}
