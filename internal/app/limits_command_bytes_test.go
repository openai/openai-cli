package app

import "testing"

func TestLimitsCommandOmitsUnrepresentablePowerShell(t *testing.T) {
	for _, tc := range []struct{ name, project, executable string }{
		{name: "argument", project: "synthetic-\x9b2J", executable: "openai"},
		{name: "executable", executable: "/synthetic/\x9b2J/openai"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command, reason := limitsCommand(limitsChange{Kind: "limit_set", Amount: 100}, tc.project, nil, false, "pwsh", tc.executable)
			if command != "" || reason == "" {
				t.Errorf("limitsCommand(project=%q, executable=%q) = (%q, %q), want omitted command and reason", tc.project, tc.executable, command, reason)
			}
		})
	}
}
