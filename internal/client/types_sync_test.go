package client

import (
	"encoding/json"
	"testing"
)

func TestAPIv1Phase1StructSync(t *testing.T) {
	rawHealth := `{"ruleId":"rule-gh","domain":"github.com","ip":"140.82.121.4","port":443,"healthy":true,"latencyMs":12.5}`
	var hi HealthCheckItem
	if err := json.Unmarshal([]byte(rawHealth), &hi); err != nil {
		t.Fatalf("unmarshal HealthCheckItem: %v", err)
	}
	if hi.RuleID != "rule-gh" || hi.Domain != "github.com" {
		t.Fatalf("unexpected HealthCheckItem: %+v", hi)
	}

	rawProxy := `{"enabled":true,"listen":"127.0.0.1:443","httpListen":"127.0.0.1:80","sniMode":"fragment","caDir":"ca","nssUser":"alice","nssDataHome":"/home/alice/.pki","insecureUpstream":true}`
	var pc ProxyConfig
	if err := json.Unmarshal([]byte(rawProxy), &pc); err != nil {
		t.Fatalf("unmarshal ProxyConfig: %v", err)
	}
	if pc.CADir != "ca" || pc.NSSUser != "alice" || pc.NSSDataHome != "/home/alice/.pki" || !pc.InsecureUpstream || pc.SNIMode != "fragment" {
		t.Fatalf("unexpected ProxyConfig: %+v", pc)
	}
}
