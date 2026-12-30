package mast

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The development setup can be reached from its own machine alone, and has no
// password that is in the repository.
func TestComposeStaysLocal(t *testing.T) {
	compose, err := os.ReadFile("../../deploy/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ports := regexp.MustCompile(`(?m)^\s*- "?([^"\s]*:\d+)"?$`).FindAllStringSubmatch(string(compose), -1)
	if len(ports) != 5 {
		t.Errorf("%d published ports found, want 5: %v", len(ports), ports)
	}
	for _, p := range ports {
		if !strings.HasPrefix(p[1], "127.0.0.1:") {
			t.Errorf("port %s is published on every address", p[1])
		}
	}
	if strings.Contains(string(compose), "POSTGRES_PASSWORD:") {
		t.Error("the password of PostgreSQL is in compose.yaml")
	}
}
