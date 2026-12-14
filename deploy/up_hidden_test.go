package deploy

import (
	"strings"
	"testing"
)

func TestMakeUpProtectsEachRunningIntegrationSetting(t *testing.T) {
	for _, tc := range []struct {
		composeName    string
		containerEntry string
	}{
		{"TELEGRAM_BOT_TOKEN", "BACKPACK_TELEGRAM_BOT_TOKEN=pretend-bot-grove"},
		{"TELEGRAM_USER_ID", "BACKPACK_TELEGRAM_USER_ID=83026"},
		{"BACKPACK_PUBLIC_URL", "BACKPACK_PUBLIC_URL=https://grove.example.test"},
	} {
		t.Run(tc.composeName, func(t *testing.T) {
			r := makeUp(t, "", 0, []string{tc.containerEntry}, "UP_STOPPED_TUNNEL=yes")
			_, value, _ := strings.Cut(tc.containerEntry, "=")
			if r.code == 0 || !strings.Contains(r.output, tc.composeName) || strings.Contains(r.output, value) ||
				r.settings != "" || strings.Contains(r.calls, " start cloudflared") {
				t.Fatalf("exit %d, output %q, calls %q", r.code, r.output, r.calls)
			}
		})
	}
}

func TestMakeUpUsesProcessOverridesAndLiteralFileValues(t *testing.T) {
	const literal = "pretend $(printf expanded) # part=two"
	r := makeUp(t, "# locally maintained\n\nBACKPACK_GITHUB_SECRET=file-hook\n"+
		"TELEGRAM_BOT_TOKEN="+literal+"\nTELEGRAM_USER_ID=45631\n"+
		"BACKPACK_PUBLIC_URL=https://fern.example.test",
		0o400, []string{"BACKPACK_GITHUB_SECRET=prior-hook"}, "BACKPACK_GITHUB_SECRET=shell-hook")
	want := "shell-hook\n" + literal + "\n45631\nhttps://fern.example.test\n"
	if r.code != 0 || r.settings != want {
		t.Fatalf("exit %d, Compose settings %q, output %q", r.code, r.settings, r.output)
	}
	for _, value := range []string{"file-hook", "shell-hook", literal, "45631", "https://fern.example.test"} {
		if strings.Contains(r.output, value) || strings.Contains(r.calls, value) {
			t.Error("a deployment value appeared in command output or arguments")
		}
	}
}

func TestMakeUpRefusesToClearARunningSettingWithAnEmptyOverride(t *testing.T) {
	r := makeUp(t, "BACKPACK_GITHUB_SECRET=pretend-hook-cedar\n", 0o600,
		[]string{"BACKPACK_GITHUB_SECRET=running-hook"}, "BACKPACK_GITHUB_SECRET=")
	if r.code == 0 || !strings.Contains(r.output, "BACKPACK_GITHUB_SECRET") || r.settings != "" {
		t.Fatalf("exit %d, output %q, calls %q", r.code, r.output, r.calls)
	}
}

func TestMakeUpRejectsADeploymentFileAccessibleToOthers(t *testing.T) {
	const token = "pretend-bot-flint"
	r := makeUp(t, "TELEGRAM_BOT_TOKEN="+token+"\n", 0o640, nil)
	if r.code == 0 || r.settings != "" || !strings.Contains(r.output, ".env.deploy") ||
		strings.Contains(r.output, token) {
		t.Fatalf("exit %d, output %q, calls %q", r.code, r.output, r.calls)
	}
}

func TestMakeUpAllowsAnUnconfiguredStack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running []string
	}{
		{"first start", nil},
		{"optional settings empty", []string{"BACKPACK_GITHUB_SECRET=", "BACKPACK_TELEGRAM_BOT_TOKEN=", "BACKPACK_TELEGRAM_USER_ID=", "BACKPACK_PUBLIC_URL="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := makeUp(t, "", 0, tc.running)
			if r.code != 0 || r.settings != "\n\n\n\n" {
				t.Fatalf("exit %d, Compose settings %q, output %q", r.code, r.settings, r.output)
			}
		})
	}
}

func TestMakeUpStopsWhenTheRunningSettingsCannotBeChecked(t *testing.T) {
	for _, step := range []string{"list", "inspect"} {
		t.Run(step, func(t *testing.T) {
			const private = "pretend-hook-quartz"
			r := makeUp(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=" + private},
				"UP_ERROR="+step, "UP_ERROR_TEXT=docker failure: "+private)
			if r.code == 0 || r.settings != "" || !strings.Contains(r.output, "could not check running Backpack settings") ||
				strings.Contains(r.output, private) {
				t.Fatalf("exit %d, output %q, calls %q", r.code, r.output, r.calls)
			}
		})
	}
}

func TestMakeUpUsesTheSelectedContextAndResumesTheTunnel(t *testing.T) {
	r := makeUp(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=pretend-hook-mesa"},
		"BACKPACK_DOCKER_CONTEXT=sample-remote", "BACKPACK_GITHUB_SECRET=pretend-hook-mesa", "UP_STOPPED_TUNNEL=yes")
	if r.code != 0 || r.settings != "pretend-hook-mesa\n\n\n\n" {
		t.Fatalf("exit %d, Compose settings %q, output %q", r.code, r.settings, r.output)
	}
	for _, call := range strings.Split(strings.TrimSpace(r.calls), "\n") {
		if !strings.HasPrefix(call, "sample-remote ") {
			t.Errorf("Docker call used another context: %q", call)
		}
	}
	up := strings.Index(r.calls, " up -d --build")
	start := strings.Index(r.calls, " start cloudflared")
	if up == -1 || start <= up {
		t.Fatalf("expected the stack to start before the tunnel, Docker calls %q", r.calls)
	}
}
