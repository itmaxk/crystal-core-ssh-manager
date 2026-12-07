package main

import (
	"flag"
	"fmt"
	"os"

	"ssh-launcher/internal/cli"
)

func main() {
	// --chat: команды чата для ИИ-агентов (GUI-бинарник на Windows без консоли).
	for _, arg := range os.Args[1:] {
		if cli.IsChatFlag(arg) {
			os.Exit(cli.RunChat(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
		}
	}

	connectHostID := flag.String("connect", "", "Host ID to connect via CLI wrapper")
	sessionID := flag.String("session", "", "Unique session ID for IPC tracking")
	runScript := flag.String("run", "", "Name of a predefined script to run on the host (vps-setup)")
	flag.Parse()

	if *connectHostID == "" {
		fmt.Fprintln(os.Stderr, "usage: ssh-launcher-cli --connect <host_id> --session <session_id>\n       ssh-launcher-cli --chat help")
		os.Exit(1)
	}
	os.Exit(cli.Run(*connectHostID, *sessionID, *runScript))
}
