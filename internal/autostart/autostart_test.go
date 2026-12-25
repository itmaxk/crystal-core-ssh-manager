package autostart

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestDesktopExecQuote(t *testing.T) {
	cases := map[string]string{
		"/opt/app/ssh-launcher": `"/opt/app/ssh-launcher"`,
		"/home/me/My Apps/app":  `"/home/me/My Apps/app"`,
		`/x/a"b`:                `"/x/a\\"b"`,
		"/x/$HOME/`id`":         "\"/x/\\\\$HOME/\\\\`id\\\\`\"",
		`/x/back\slash`:         `"/x/back\\\\slash"`,
		"/x/100%":               `"/x/100%%"`,
	}
	for in, want := range cases {
		if got := desktopExecQuote(in); got != want {
			t.Errorf("desktopExecQuote(%q) = %s, want %s", in, got, want)
		}
	}
	entry := desktopEntry("/opt/app/ssh-launcher")
	if !strings.Contains(entry, "Exec=\"/opt/app/ssh-launcher\" --autostart\n") || !strings.HasPrefix(entry, "[Desktop Entry]\n") {
		t.Fatalf("bad desktop entry:\n%s", entry)
	}
}

func TestLaunchAgentPlistIsValidXML(t *testing.T) {
	exe := "/Applications/A & B <x>.app/Contents/MacOS/app"
	plist := launchAgentPlist(exe)
	dec := xml.NewDecoder(strings.NewReader(plist))
	dec.Strict = true
	var strs []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "string" {
			var v string
			if err := dec.DecodeElement(&v, &se); err != nil {
				t.Fatal(err)
			}
			strs = append(strs, v)
		}
	}
	if len(strs) < 3 || strs[1] != exe || strs[2] != Flag {
		t.Fatalf("ProgramArguments = %q, want [%q %q]", strs, exe, Flag)
	}
}

func TestWindowsCommand(t *testing.T) {
	if got := windowsCommand(`C:\Program Files\CC\app.exe`); got != `"C:\Program Files\CC\app.exe" --autostart` {
		t.Fatalf("got %s", got)
	}
}
