package deploy

import (
	"os"
	"strings"
	"testing"
)

// makeTunnel runs `make tunnel` in an isolated checkout with fake Docker.
func makeTunnel(t *testing.T, config string, mode os.FileMode, running []string, env ...string) upResult {
	t.Helper()
	return makeRun(t, "tunnel", config, mode, running, env...)
}

func TestMakeTunnelDeploysWithTheSettingsLikeMakeUp(t *testing.T) {
	config := "BACKPACK_GITHUB_SECRET=pretend-hook-larch\n" +
		"TELEGRAM_BOT_TOKEN=pretend-bot-larch\n" +
		"TELEGRAM_USER_ID=72819\n" +
		"BACKPACK_PUBLIC_URL=https://larch.example.test\n"
	r := makeTunnel(t, config, 0o600, []string{
		"BACKPACK_GITHUB_SECRET=pretend-hook-larch",
		"BACKPACK_TELEGRAM_BOT_TOKEN=pretend-bot-larch",
		"BACKPACK_TELEGRAM_USER_ID=72819",
		"BACKPACK_PUBLIC_URL=https://larch.example.test",
	}, "CLOUDFLARE_TOKEN=pretend-tunnel-token")
	want := "pretend-hook-larch\npretend-bot-larch\n72819\nhttps://larch.example.test\n"
	if r.code != 0 || r.settings != want {
		t.Fatalf("exit %d, Compose settings %q, output %q", r.code, r.settings, r.output)
	}
	up := ""
	for _, call := range strings.Split(r.calls, "\n") {
		if strings.Contains(call, " up ") {
			up = call
		}
	}
	if !strings.Contains(up, "--profile tunnel") {
		t.Errorf("make tunnel started the stack without the tunnel profile: %q", r.calls)
	}
	for _, value := range strings.Split(strings.TrimSuffix(r.settings, "\n"), "\n") {
		if strings.Contains(r.output, value) || strings.Contains(r.calls, value) {
			t.Error("a deployment value appeared in command output or arguments")
		}
	}
}

func TestMakeTunnelRefusesToLoseARunningSetting(t *testing.T) {
	const secret = "pretend-hook-birch"
	r := makeTunnel(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=" + secret},
		"CLOUDFLARE_TOKEN=pretend-tunnel-token")
	if r.code == 0 || !strings.Contains(r.output, "BACKPACK_GITHUB_SECRET") {
		t.Fatalf("exit %d, output %q", r.code, r.output)
	}
	if r.settings != "" || strings.Contains(r.calls, " up ") {
		t.Error("make tunnel changed the stack after finding a missing setting")
	}
	if strings.Contains(r.output, secret) {
		t.Error("the refusal printed the running webhook secret")
	}
}

func TestMakeTunnelRefusesToLoseASettingInAContainerThatIsNotRunning(t *testing.T) {
	const secret = "pretend-hook-willow"
	r := makeTunnel(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=" + secret},
		"UP_STATE=exited", "CLOUDFLARE_TOKEN=pretend-tunnel-token")
	if r.code == 0 || !strings.Contains(r.output, "BACKPACK_GITHUB_SECRET") {
		t.Fatalf("exit %d, output %q", r.code, r.output)
	}
	if r.settings != "" || strings.Contains(r.calls, " up ") {
		t.Error("make tunnel changed the stack after finding a missing setting")
	}
	if strings.Contains(r.output, secret) {
		t.Error("the refusal printed the setting held by the stopped container")
	}
}

func TestMakeTunnelNeedsTheTunnelToken(t *testing.T) {
	r := makeTunnel(t, "", 0, nil)
	if r.code == 0 || !strings.Contains(r.output, "CLOUDFLARE_TOKEN") {
		t.Fatalf("exit %d, output %q", r.code, r.output)
	}
	if r.calls != "" || r.settings != "" {
		t.Errorf("make tunnel ran Docker without a tunnel token: %q", r.calls)
	}
}
