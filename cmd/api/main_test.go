package main

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// The Helm chart may only set names that this program reads.
func TestHelmChartSetsKnownNames(t *testing.T) {
	schema, err := os.ReadFile("../../deploy/k8s/helm/values.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var chart struct {
		Properties struct {
			Env struct {
				Properties map[string]any `json:"properties"`
			} `json:"env"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &chart); err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile("../../deploy/k8s/helm/templates/deployment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}

	names := []string{}
	for name := range chart.Properties.Env.Properties {
		names = append(names, name)
	}
	names = append(names, regexp.MustCompile(`\b[A-Z]+(?:_[A-Z]+)+\b`).FindAllString(string(template), -1)...)
	if len(names) < 14 {
		t.Fatalf("found only %q", names)
	}
	for _, name := range names {
		if !regexp.MustCompile(`env(Str|Int)\("` + name + `"`).Match(source) {
			t.Errorf("the chart sets %s, which main.go does not read", name)
		}
	}
}

func TestExampleSecretsOnlyInDevelopment(t *testing.T) {
	for _, tt := range []struct {
		env, access, refresh string
		ok                   bool
	}{
		{"development", "", "", true},
		{"production", "", "", false},
		{"production", "a", "", false},
		{"production", "", "b", false},
		{"production", "a", "b", true},
	} {
		t.Setenv("ENV", tt.env)
		t.Setenv("JWT_ACCESS_SECRET", tt.access)
		t.Setenv("JWT_REFRESH_SECRET", tt.refresh)
		if err := loadConfig().check(); (err == nil) != tt.ok {
			t.Errorf("%+v: %v", tt, err)
		}
	}
}
