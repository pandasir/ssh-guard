package ai

import (
	"slices"
	"strings"
	"testing"
)

func TestRemediationPlanOnlyLocalOperations(t *testing.T) {
	base := RemediationPlan{Version: 1, Path: "/etc/nginx/conf.d/api.conf", MainConfig: "/etc/nginx/nginx.conf", Service: "nginx", Before: strings.Repeat("a", 64), After: strings.Repeat("b", 64), Backup: "/private/config.bak"}
	for _, action := range []string{"reload", "restart"} {
		plan := base
		if err := plan.Build("save", action, true); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, step := range plan.Steps {
			got = append(got, step.Kind)
		}
		if !slices.Equal(got, []string{"save", "validate", action, "status", "verify"}) || plan.Prefix([]bool{true, true, false, true, true}) != 2 || plan.Prefix([]bool{true}) != 0 {
			t.Fatal(got)
		}
	}
	for _, action := range []string{"other", "install", "deploy", "upgrade", "delete", "restart app", "nginx -t", "status; echo command"} {
		plan := base
		if plan.Build("save", action, false) == nil {
			t.Fatalf("accepted %s", action)
		}
	}
	for name, edit := range map[string]func(*RemediationPlan){
		"escape":          func(p *RemediationPlan) { p.Path = "/etc/../opt/x" },
		"version":         func(p *RemediationPlan) { p.Version = 0 },
		"backup":          func(p *RemediationPlan) { p.Backup = "" },
		"same target":     func(p *RemediationPlan) { p.Backup = p.Path },
		"new digest":      func(p *RemediationPlan) { p.After = "" },
		"argument":        func(p *RemediationPlan) { p.Service = "nginx --extra" },
		"command":         func(p *RemediationPlan) { p.Steps[2].Kind = "systemctl restart nginx" },
		"cycle":           func(p *RemediationPlan) { p.Steps[0].Requires = 2 },
		"skip validation": func(p *RemediationPlan) { p.Steps[1].Kind = "reload" },
		"over budget":     func(p *RemediationPlan) { p.Steps = make([]RemediationStep, 13) },
	} {
		t.Run(name, func(t *testing.T) {
			p := base
			if err := p.Build("save", "reload", false); err != nil {
				t.Fatal(err)
			}
			edit(&p)
			if p.Validate() == nil {
				t.Fatal("accepted invalid plan")
			}
		})
	}
}
