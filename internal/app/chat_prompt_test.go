//go:build !windows

package app

import (
	"strings"
	"testing"

	"ssh-launcher/internal/db"
)

func TestChatAgentPrompt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a := newTestApp(t)
	h, err := a.SaveHost(db.Host{Name: "spain-01", Hostname: "82.70.72.77", Port: 2222, Username: "cc-spain", EnvTag: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetChatAgentPrompt(); err == nil {
		t.Fatal("prompt without configured chat")
	}
	a.chatCfg = chatConfig{HubHostID: h.ID, DisplayName: "Макс"}

	prompt, err := a.GetChatAgentPrompt()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--chat read", "--chat send --name", "--chat wait --after", "--chat download",
		"ssh -p 2222 cc-spain@82.70.72.77 '~/crystal-core-chat/cc-chat read'",
		"«spain-01»", "без явного подтверждения",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}

	// С выданным агенту доступом используется его ssh-команда.
	grant := AgentGrant{HostID: h.ID, Mode: "shell", SSHCommand: "sudo -u cc-agent ssh -i /home/cc-agent/.ssh/id_ed25519 -p 2222 cc-spain@82.70.72.77"}
	if err := saveAgentAccess(&agentAccessFile{Username: "cc-agent", Grants: []AgentGrant{grant}}); err != nil {
		t.Fatal(err)
	}
	prompt, err = a.GetChatAgentPrompt()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, grant.SSHCommand+" '~/crystal-core-chat/cc-chat send") {
		t.Errorf("grant command not used:\n%s", prompt)
	}
	t.Log("\n" + prompt)
}
