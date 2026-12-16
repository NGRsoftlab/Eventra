package playbook

import (
	"context"
	"fmt"
	"strings"
	"time"

	"epsgen/internal/sshclient"
)

const probeCommand = `printf 'os=%s\narch=%s\nuid=%s\n' "$(uname -s)" "$(uname -m)" "$(id -u)"; ` +
	`command -v systemctl >/dev/null 2>&1 && echo systemd=yes || echo systemd=no`

func probe(ctx context.Context, conn *sshclient.Connection, password string, wait time.Duration) (Preflight, privilege, error) {
	probeCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	result, err := conn.Run(probeCtx, probeCommand)
	if err != nil {
		return Preflight{}, privilege{}, err
	}
	if err := result.Err(); err != nil {
		return Preflight{}, privilege{}, err
	}

	info := Preflight{}
	uid := ""
	for _, line := range strings.Split(result.Stdout, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		switch key {
		case "os":
			info.OS = value
		case "arch":
			info.Arch = value
		case "uid":
			uid = value
		case "systemd":
			info.Systemd = value == "yes"
		}
	}

	priv := privilege{root: uid == "0"}
	info.Root = priv.root
	if priv.root {
		return info, priv, nil
	}

	if check, checkErr := conn.Run(probeCtx, "sudo -n true"); checkErr == nil && !check.Failed() {
		priv.prefix = "sudo -n"
		info.Sudo = true
		return info, priv, nil
	}
	if strings.TrimSpace(password) == "" {
		return info, priv, nil
	}
	check, checkErr := conn.Exec(probeCtx, sshclient.CommandRequest{
		Command: "sudo -S -p '' true",
		Stdin:   password + "\n",
	})
	if checkErr == nil && !check.Failed() {
		priv.prefix = "sudo -S -p ''"
		priv.password = password + "\n"
		info.Sudo = true
	}
	return info, priv, nil
}

func (r *Runner) Preflight(ctx context.Context, target sshclient.Target, actor sshclient.Actor) (Preflight, error) {
	if !r.Ready() {
		return Preflight{}, fmt.Errorf("playbook: runner is not initialised")
	}
	conn, err := r.dialer.Dial(ctx, target, actor)
	if err != nil {
		return Preflight{}, err
	}
	defer func() { _ = conn.Close() }()

	info, _, err := probe(ctx, conn, target.Password, r.opts.CommandWait)
	if err != nil {
		return Preflight{}, err
	}
	info.Fingerprint = conn.Fingerprint
	return info, nil
}
