package sshhost_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost"
)

// code drops comment lines and trailing comments, so the scanners look at what runs.
func code(script string) string {
	var b strings.Builder
	for _, l := range strings.Split(script, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") {
			continue
		}
		if i := strings.Index(l, " # "); i >= 0 {
			l = l[:i]
		}
		b.WriteString(l + "\n")
	}
	// Messages printed to the user ("… run: wsl --shutdown") are not commands: drop double-quoted text that has no
	// command substitution in it.
	return message.ReplaceAllStringFunc(b.String(), func(q string) string {
		if strings.Contains(q, "$(") || strings.Contains(q, "`") {
			return q
		}
		return `""`
	})
}

var message = regexp.MustCompile(`"[^"\n]*"`)

// forbidden are the operations KIN-A-30 §4.4 rules out without the Owner's explicit confirmation.
var forbidden = map[string]*regexp.Regexp{
	"Docker daemon restart/stop/reload":   regexp.MustCompile(`(systemctl|service)[ \t]+([^\s]+[ \t]+)*(restart|stop|reload|disable|kill|mask)[ \t]+([^\s]+[ \t]+)*docker`),
	"global Docker configuration":         regexp.MustCompile(`daemon\.json|/etc/docker|dockerd[ \t]`),
	"touching containers/volumes/network": regexp.MustCompile(`docker[ \t]+(rm|rmi|stop|kill|restart|pause|update|system|container|volume|network|image|compose[ \t]+(down|up|rm|stop|restart))\b`),
	"firewall or routing":                 regexp.MustCompile(`\b(iptables|ip6tables|ufw|firewall-cmd)[ \t]|\bnft[ \t]+(-f|add|create|delete|destroy|flush|insert|replace)\b|\bip[ \t]+(link|addr|address|route|rule)[ \t]|sysctl[ \t]+-w`),
	"SSH configuration":                   regexp.MustCompile(`/etc/ssh|sshd_config|authorized_keys`),
	"OS upgrade":                          regexp.MustCompile(`apt(-get)?[ \t]+([^\s]+[ \t]+)*(upgrade|dist-upgrade|full-upgrade)|do-release-upgrade|unattended-upgrade`),
	"reboot or shutdown":                  regexp.MustCompile(`\b(reboot|shutdown|poweroff|halt)\b|init[ \t]+[06]|systemctl[ \t]+(reboot|poweroff|halt|kexec)`),
}

// Acceptance 5: none of the scripts sent to a server does what §4.4 forbids.
func TestScriptsHaveNoForbiddenOperations(t *testing.T) {
	t.Parallel()
	scripts := map[string]string{
		"preflight.sh":      sshhost.PreflightScript,
		"install.sh (job)":  sshhost.InstallScript,
		"install.sh (repo)": string(kindevai.InstallScript),
	}
	for name, s := range scripts {
		c := code(s)
		for what, re := range forbidden {
			if m := re.FindString(c); m != "" {
				t.Errorf("%s: %s: %q", name, what, m)
			}
		}
	}
	// The scanner itself must catch each of them.
	for what, sample := range map[string]string{
		"Docker daemon restart/stop/reload":   "systemctl restart docker",
		"global Docker configuration":         "cat >/etc/docker/daemon.json",
		"touching containers/volumes/network": "docker system prune -af",
		"firewall or routing":                 "ufw allow 22",
		"SSH configuration":                   "sed -i s/x/y/ /etc/ssh/sshd_config",
		"OS upgrade":                          "apt-get -y dist-upgrade",
		"reboot or shutdown":                  "shutdown -r now",
	} {
		if !forbidden[what].MatchString(sample) {
			t.Errorf("the %s pattern misses %q", what, sample)
		}
	}
}

var (
	redirect = regexp.MustCompile(`>{1,2}\s*("?[$/][^\s;|&)]*)`)
	writes   = regexp.MustCompile(`\b(rm|mv|cp|mkdir|rmdir|touch|chmod|chown|ln|tee|dd|truncate|useradd|usermod|groupadd|` +
		`apt(-get)?[ \t]+(\S+[ \t]+)*(install|remove|purge|update|upgrade|autoremove)|dpkg[ \t]+-[iPr]|install[ \t]+-|mktemp|sed[ \t]+-i|systemctl[ \t]+(start|stop|restart|reload|enable|disable|daemon-reload)|` +
		`docker[ \t]+(run|create|start|pull|exec|build|login))\b`)
)

// Acceptance 5: the preflight changes nothing on the server — no file written, nothing installed or started.
func TestPreflightIsReadOnly(t *testing.T) {
	t.Parallel()
	c := code(sshhost.PreflightScript)
	for _, m := range redirect.FindAllStringSubmatch(c, -1) {
		if m[1] != "/dev/null" {
			t.Errorf("preflight writes to %s", m[1])
		}
	}
	if m := writes.FindAllString(c, -1); len(m) > 0 {
		t.Errorf("preflight runs commands that change the system: %q", m)
	}
	if !redirect.MatchString("echo x >/etc/passwd") || !writes.MatchString("mkdir -p /x") {
		t.Error("the read-only scanner misses writes")
	}
}
