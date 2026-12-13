package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestMainKeyRotationPlan(t *testing.T) {
	env := []string{"OPENAI_BASE_URL=", "OPENAI_ADMIN_KEY=synthetic-inventory-admin-key"}
	for _, tc := range []struct {
		owner, inspect, create, revoke string
		flags                          []string
	}{
		{"admin", "admin admin-api-keys retrieve --key-id key_original", "admin admin-api-keys create", "admin admin-api-keys delete --help", nil},
		{"service-account", "projects api-keys retrieve --project-id proj_demo --api-key-id key_original", "projects service-accounts api-keys create --project-id proj_demo --service-account-id user_demo", "projects api-keys delete --help", []string{"--project-id", "proj_demo", "--service-account-id", "user_demo"}},
		{"user", "projects api-keys retrieve --project-id proj_demo --api-key-id key_original", "create a replacement in Platform", "projects api-keys delete --help", []string{"--project-id", "proj_demo"}},
	} {
		t.Run(tc.owner, func(t *testing.T) {
			args := append([]string{"openai", "--organization", "org_demo", "org", "keys", "rotation-plan", "--owner", tc.owner, "--key-id", "key_original"}, tc.flags...)
			got := runMainDispatchWithEnv(t, "bash", env, args...)
			if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, "Preview only") || !strings.Contains(got.stdout, "--organization org_demo "+tc.inspect) ||
				!strings.Contains(got.stdout, tc.create) || !strings.Contains(got.stdout, "NEW_KEY_ID") || !strings.Contains(got.stdout, tc.revoke) ||
				strings.Index(got.stdout, "Verify each workload") < 0 || strings.Index(got.stdout, "Verify each workload") >= strings.Index(got.stdout, tc.revoke) {
				t.Fatalf("bad preview: %+v", got)
			}
			if tc.owner == "user" && strings.Contains(got.stdout, "api-keys create") || (tc.owner != "user" && !strings.Contains(got.stdout, "--secret-output ./private/replacement.json")) {
				t.Fatalf("unsupported creation instructions: %+v", got)
			}
			got = runMainDispatchWithEnv(t, "bash", env, append(args, "--format", "json")...)
			if got.code != 0 || got.stderr != "" || !json.Valid([]byte(got.stdout)) || gjson.Get(got.stdout, "owner").String() != tc.owner {
				t.Fatalf("invalid JSON plan: %+v", got)
			}
			if !strings.Contains(got.stdout, "metadata omits scopes") || strings.Contains(got.stdout, "spend limits may be absent") != (tc.owner != "admin") ||
				strings.Count(got.stdout, "Platform or trusted configuration. Stop if unknown.") != 2 ||
				strings.Index(got.stdout, "Stop if unknown.") >= strings.Index(got.stdout, tc.create) ||
				strings.LastIndex(got.stdout, "Stop if unknown.") <= strings.Index(got.stdout, "NEW_KEY_ID") ||
				strings.LastIndex(got.stdout, "Stop if unknown.") >= strings.Index(got.stdout, "Deploy the replacement") {
				t.Fatalf("permissions need independent verification before creation and deployment: %s", got.stdout)
			}
			if tc.owner == "service-account" {
				verify := strings.Index(got.stdout, "service-accounts retrieve")
				if verify < 0 || verify >= strings.Index(got.stdout, tc.create) {
					t.Fatal("must verify the supplied service account before issuing a key")
				}
			}
			for _, step := range gjson.Get(got.stdout, "steps").Array() {
				command := step.Get("command").String()
				if command == "" {
					continue
				}
				if strings.Contains(command, " delete ") && !strings.HasSuffix(command, " delete --help") {
					t.Fatalf("provided a deletion command: %s", command)
				}
				// Check every suggested command against the public parser without executing it.
				fields := strings.Fields(command)
				if fields[len(fields)-1] != "--help" {
					fields = append(fields, "--help")
				}
				help := runMainDispatchWithEnv(t, "bash", env, fields...)
				if help.code != 0 || help.stderr != "" || help.stdout == "" {
					t.Fatalf("command %q did not resolve: %+v", command, help)
				}
			}
		})
	}
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "org", "keys", "rotation-plan", "--owner", "service-account")
	if got.code != 0 || !strings.Contains(got.stdout, "admin projects list") || !strings.Contains(got.stdout, "service-accounts list") {
		t.Fatalf("missing offline discovery: %+v", got)
	}
}

func TestMainKeyRotationReadableSteps(t *testing.T) {
	for _, owner := range []string{"admin", "user", "service-account"} {
		got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL="}, "openai", "org", "keys", "rotation-plan", "--owner", owner)
		if got.code != 0 || got.stderr != "" {
			t.Fatalf("unexpected %s preview: %+v", owner, got)
		}
		if !strings.Contains(got.stdout, "Preview only.\nReplace uppercase placeholders first.\n") {
			t.Fatalf("missing preview guidance: %s", got.stdout)
		}
		var wrapped, command bool
		for _, line := range strings.Split(got.stdout, "\n") {
			if strings.HasPrefix(line, "   openai ") {
				command = true
				continue
			}
			if len(line) > 79 {
				t.Fatalf("prose exceeds the default help width: %q", line)
			}
			if strings.HasPrefix(line, "   ") {
				wrapped = true
			}
		}
		if !wrapped || !command {
			t.Fatalf("expected indented prose and copyable commands: %s", got.stdout)
		}
	}
}

func TestMainKeyRotationPlanRejectsUnsafeInput(t *testing.T) {
	env := []string{"OPENAI_BASE_URL=", "OPENAI_ADMIN_KEY=synthetic-inventory-admin-key"}
	for _, flags := range [][]string{
		{"--owner", "other"}, {"--owner", "admin", "--project-id", "proj_demo"}, {"--owner", "user", "--service-account-id", "user_demo"},
		{"--owner", "user", "--project-id", "proj_demo;echo example"}, {"--owner", "user", "--project-id", "--debug"},
		{"--owner", "service-account", "--service-account-id", "synthetic-inventory-admin-key"},
		{"--owner", "admin", "--key-id", "sk-private"}, {"--owner", "admin", "--format", "csv"}, {"--owner", "admin", "--raw-output"},
		{"--owner", "admin", "--organization", "org_test;echo example"},
	} {
		args := append([]string{"openai", "org", "keys", "rotation-plan"}, flags...)
		got := runMainDispatchWithEnv(t, "bash", env, args...)
		if got.code == 0 || got.stdout != "" || strings.Contains(got.stderr, "sk-private") || strings.Contains(got.stderr, "synthetic-inventory-admin-key") {
			t.Fatalf("bad input accepted or exposed: %v %+v", flags, got)
		}
	}
}

func TestMainKeyRotationUsesEffectiveScope(t *testing.T) {
	env := append(profileProcessEnvironment(t.TempDir()), "OPENAI_BASE_URL=")
	for _, args := range [][]string{
		{"openai", "profile", "create", "work"},
		{"openai", "profile", "set", "work", "--organization=org_work", "--project=proj_work"},
	} {
		got := runMainDispatchWithEnv(t, "bash", env, args...)
		if got.code != 0 {
			t.Fatalf("profile fixture: %+v", got)
		}
	}
	for _, tc := range []struct {
		name         string
		flags, extra []string
		want         string
	}{
		{"header overrides flag", []string{"--organization", "org_one", "--header", "OpenAI-Organization: org_two"}, nil, "--organization org_two"},
		{"literal header", []string{"-H", "openai-organization: org_two"}, nil, "--organization org_two"},
		{"inherited header", nil, []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_inherited"}, "--organization org_inherited"},
		{"selected profile", []string{"--profile=work"}, nil, "--profile= --organization org_work --project proj_work"},
		{"profile with override", []string{"--profile=work", "-H", "OpenAI-Organization: org_header"}, nil, "--profile= --organization org_header --project proj_work"},
		{"custom base", []string{"--base-url", "https://example.com/v1"}, nil, ""},
		{"inherited custom base", nil, []string{"OPENAI_BASE_URL=https://example.com/v1"}, ""},
		{"other header", []string{"-H", "X-Tenant: synthetic-private"}, nil, ""},
		{"inherited other header", nil, []string{"OPENAI_CUSTOM_HEADERS=X-Tenant: synthetic-private"}, ""},
		{"explicit credential", []string{"--admin-api-key", "synthetic-private"}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"openai"}, tc.flags...)
			args = append(args, "org", "keys", "rotation-plan", "--owner", "admin", "--format", "json")
			got := runMainDispatchWithEnv(t, "bash", append(env, tc.extra...), args...)
			if tc.want == "" {
				if got.code == 0 || got.stdout != "" || strings.Contains(got.stderr, "synthetic-private") {
					t.Fatalf("unsafe scope: %+v", got)
				}
				return
			}
			if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, tc.want) || strings.Contains(got.stdout, "org_one") {
				t.Fatalf("bad context: %+v", got)
			}
			for _, step := range gjson.Get(got.stdout, "steps").Array() {
				command := step.Get("command").String()
				if command != "" && !strings.Contains(command, tc.want) {
					t.Fatalf("scope missing from %s", command)
				}
			}
		})
	}
}

func TestMainKeyRotationProtectsSelectors(t *testing.T) {
	const private = "syntheticprivate"
	basic := base64.StdEncoding.EncodeToString([]byte("synthetic:" + private))
	for _, tc := range []struct {
		name      string
		args, env []string
	}{
		{"basic", []string{"-H", "Authorization: Basic " + basic}, nil},
		{"query", []string{"--base-url", "https://example.com/v1?token=" + private}, nil},
		{"inherited custom key", nil, []string{"OPENAI_CUSTOM_HEADERS=X-API-Key: " + private}},
		{"previous base", []string{"--base-url", "https://example.com/v1?token=" + private, "--base-url="}, nil},
	} {
		for _, selector := range []string{"--key-id", "--service-account-id", "--project-id", "--organization", "--project"} {
			t.Run(tc.name+selector, func(t *testing.T) {
				args := append([]string{"openai"}, tc.args...)
				args = append(args, "org", "keys", "rotation-plan", "--owner", "service-account", selector, "id_"+private)
				got := runMainDispatchWithEnv(t, "bash", append([]string{"OPENAI_BASE_URL="}, tc.env...), args...)
				if got.code == 0 || got.stdout != "" || strings.Contains(got.stderr, private) || !strings.Contains(got.stderr, "exact IDs") {
					t.Fatalf("selector leaked or failed for wrong reason: %+v", got)
				}
			})
		}
	}
}
