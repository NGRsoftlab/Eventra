package playbook

import (
	"fmt"
	"strings"

	"epsgen/internal/sshclient"
)

const (
	BinaryPath               = "/usr/local/bin/epsgen-generator"
	ConfigDir                = "/etc/epsgen-generator"
	UnitPath                 = "/etc/systemd/system/epsgen-generator@.service"
	UnitTemplate             = "epsgen-generator@"
	StateDir                 = "/var/lib/epsgen-generator"
	ServiceUser              = "epsgen"
	ServiceGroup             = "epsgen"
	ScriptRunnerBinaryPath   = "/usr/local/bin/epsgen-script-runner"
	ScriptRunnerConfigDir    = "/etc/epsgen-script-runner"
	ScriptRunnerUnitPath     = "/etc/systemd/system/epsgen-script-runner@.service"
	ScriptRunnerUnitTemplate = "epsgen-script-runner@"
	ScriptRunnerStateDir     = "/var/lib/epsgen-script-runner"
	ServiceInstance          = "agent"
)

func configPath(component string) string {
	return componentConfigDir(component) + "/" + ServiceInstance + ".json"
}

func tlsDir(component string) string {
	return componentStateDir(component) + "/" + ServiceInstance + "/tls"
}

func tlsCAPath(component string) string {
	return tlsDir(component) + "/ca.crt"
}

func tlsCertPath(component string) string {
	return tlsDir(component) + "/client.crt"
}

func tlsKeyPath(component string) string {
	return tlsDir(component) + "/client.key"
}

func unitTemplate(component string) string {
	if component == "script_runner" {
		return ScriptRunnerUnitTemplate
	}
	return UnitTemplate
}

func unitName(component string) string {
	return unitTemplate(component) + ServiceInstance + ".service"
}

func legacyCleanupCommand(component string) string {
	return fmt.Sprintf(`for f in %s/*.json; do [ -e "$f" ] || continue; i=$(basename "$f" .json); `+
		`[ "$i" = %s ] && continue; systemctl disable --now "%s$i.service" >/dev/null 2>&1 || true; `+
		`rm -f "$f"; rm -rf %s/"$i"; echo "$i"; done`,
		shellQuote(componentConfigDir(component)), ServiceInstance, unitTemplate(component),
		shellQuote(componentStateDir(component)))
}

func componentBinaryPath(component string) string {
	if component == "script_runner" {
		return ScriptRunnerBinaryPath
	}
	return BinaryPath
}

func componentConfigDir(component string) string {
	if component == "script_runner" {
		return ScriptRunnerConfigDir
	}
	return ConfigDir
}

func componentUnitPath(component string) string {
	if component == "script_runner" {
		return ScriptRunnerUnitPath
	}
	return UnitPath
}

func componentStateDir(component string) string {
	if component == "script_runner" {
		return ScriptRunnerStateDir
	}
	return StateDir
}

const unitFile = `[Unit]
Description=epsgen load generator (%i)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=` + ServiceUser + `
Group=` + ServiceGroup + `
ExecStart=` + BinaryPath + ` -config ` + ConfigDir + `/%i.json
WorkingDirectory=` + StateDir + `
Restart=always
RestartSec=5
AmbientCapabilities=CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_RAW
LimitNOFILE=1048576
StandardOutput=journal
StandardError=journal
SyslogIdentifier=epsgen-generator

[Install]
WantedBy=multi-user.target
`

const scriptRunnerUnitFile = `[Unit]
Description=epsgen script runner (%i)
After=network-online.target docker.service
Wants=network-online.target docker.service

[Service]
Type=simple
User=root
Group=root
ExecStart=` + ScriptRunnerBinaryPath + ` -config ` + ScriptRunnerConfigDir + `/%i.json
WorkingDirectory=` + ScriptRunnerStateDir + `
Restart=always
RestartSec=5
LimitNOFILE=1048576
StandardOutput=journal
StandardError=journal
SyslogIdentifier=epsgen-script-runner

[Install]
WantedBy=multi-user.target
`

func componentUnitFile(component string) string {
	if component == "script_runner" {
		return scriptRunnerUnitFile
	}
	return unitFile
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func shellQuoteAll(values ...string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, shellQuote(value))
	}
	return strings.Join(quoted, " ")
}

type privilege struct {
	root     bool
	prefix   string
	password string
}

func (p privilege) available() bool {
	return p.root || p.prefix != ""
}

func (p privilege) request(command string, onLine func(string, string)) sshclient.CommandRequest {
	req := sshclient.CommandRequest{Command: command, OnLine: onLine}
	if p.root || p.prefix == "" {
		return req
	}
	req.Command = p.prefix + " sh -c " + shellQuote(command)
	req.Stdin = p.password
	return req
}

func installCommand(mode string, owner string, group string, from string, to string) string {
	return fmt.Sprintf("install -D -m %s -o %s -g %s %s %s",
		mode, owner, group, shellQuote(from), shellQuote(to))
}

func createUserCommand() string {
	return fmt.Sprintf(
		"(getent group %[1]s >/dev/null 2>&1 || groupadd --system %[1]s || addgroup --system %[1]s) && "+
			"(id -u %[2]s >/dev/null 2>&1 "+
			"|| useradd --system --no-create-home --shell /usr/sbin/nologin --gid %[1]s %[2]s "+
			"|| adduser --system --no-create-home --shell /usr/sbin/nologin --ingroup %[1]s %[2]s "+
			"|| adduser -S -D -H -s /sbin/nologin -G %[1]s %[2]s)",
		ServiceGroup, ServiceUser)
}
