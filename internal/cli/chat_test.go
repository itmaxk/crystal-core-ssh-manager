package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestParseChatArgs(t *testing.T) {
	id := "1796624822000000000-abc123"
	cases := []struct {
		args []string
		want chatArgs
	}{
		{[]string{"--chat", "read"}, chatArgs{cmd: "read"}},
		{[]string{"-chat=read", "--after", id, "--limit=5", "--json"}, chatArgs{cmd: "read", after: id, limit: 5, json: true}},
		{[]string{"--chat", "send", "--name", "Claude", "привет", "мир"}, chatArgs{cmd: "send", name: "Claude", rest: []string{"привет", "мир"}}},
		{[]string{"--chat", "send", "текст", "--name=Bot"}, chatArgs{cmd: "send", name: "Bot", rest: []string{"текст"}}},
		{[]string{"--chat", "send", "--name", "A", "--", "--not-a-flag"}, chatArgs{cmd: "send", name: "A", rest: []string{"--not-a-flag"}}},
		{[]string{"--chat", "download", id, "--to", "/tmp"}, chatArgs{cmd: "download", to: "/tmp", rest: []string{id}}},
		{[]string{"--chat"}, chatArgs{cmd: "help"}},
	}
	for _, c := range cases {
		got, err := parseChatArgs(c.args)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%v:\n got %+v\nwant %+v", c.args, got, c.want)
		}
	}
}

func TestParseChatArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--chat", "read", "--after", "../etc"},
		{"--chat", "read", "--limit", "-1"},
		{"--chat", "send", "--name"},
		{"--chat", "read", "--bogus"},
	} {
		if _, err := parseChatArgs(args); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
}

func TestIsChatFlag(t *testing.T) {
	for arg, want := range map[string]bool{"--chat": true, "-chat": true, "--chat=read": true, "chat": false, "--chatty": false} {
		if IsChatFlag(arg) != want {
			t.Fatalf("IsChatFlag(%q) != %v", arg, want)
		}
	}
}

func TestRunChatHelpAndBadCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := RunChat([]string{"--chat", "help"}, strings.NewReader(""), &out, &errOut); code != 0 || !strings.Contains(out.String(), "--chat send") {
		t.Fatalf("help: code %d, out %q", code, out.String())
	}
	if code := RunChat([]string{"--chat", "dance"}, strings.NewReader(""), &out, &errOut); code != 1 {
		t.Fatalf("unknown command exit code %d", code)
	}
}
