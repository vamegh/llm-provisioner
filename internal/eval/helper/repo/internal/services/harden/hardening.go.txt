// Package harden applies the optional firewall and ssh hardening.
package harden

import (
	"fmt"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

var sshPortsPlanned string

func sshService() string {
	for _, s := range []string{"ssh", "sshd"} {
		if sys.Quiet("systemctl", "cat", s+".service") {
			return s
		}
	}
	return ""
}

func sshEffectivePorts() []string {
	var p []string
	for _, l := range sys.Lines(sys.Out("sshd", "-T")) {
		f := strings.Fields(l)
		if len(f) == 2 && f[0] == "port" {
			p = append(p, f[1])
		}
	}
	if len(p) == 0 {
		return []string{"22"}
	}
	return uniqSortNum(p)
}

// LAN is the local network the firewall would allow (detected, or lan_cidr) and where it comes from.
func LAN(e *env.Env) (string, string) { return lanDetect(e) }

// SSHPorts are the ports sshd listens on now.
func SSHPorts() []string { return sshEffectivePorts() }

func uniqSortNum(p []string) []string {
	m := map[string]bool{}
	var r []string
	for _, x := range p {
		if x != "" && !m[x] {
			m[x] = true
			r = append(r, x)
		}
	}
	sort.Slice(r, func(i, j int) bool { return sys.Atoi(r[i]) < sys.Atoi(r[j]) })
	return r
}

func ipInCIDRs(ip, cidrs string) bool {
	a := net.ParseIP(ip)
	if a == nil {
		return false
	}
	for _, c := range strings.Split(cidrs, ",") {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil && n.Contains(a) {
			return true
		}
	}
	return false
}

// lanDetect returns the allowed network(s) and where they came from.
func lanDetect(e *env.Env) (string, string) {
	if e.O.LANCIDR != "auto" {
		var n []string
		for _, c := range strings.Split(e.O.LANCIDR, ",") {
			if _, nw, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
				n = append(n, nw.String())
			}
		}
		return strings.Join(n, ", "), "lan_cidr setting"
	}
	dev := ""
	f := strings.Fields(sys.Out("ip", "-4", "route", "show", "default"))
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "dev" {
			dev = f[i+1]
			break
		}
	}
	if dev == "" {
		return "", ""
	}
	for _, l := range sys.Lines(sys.Out("ip", "-4", "-o", "addr", "show", "dev", dev, "scope", "global")) {
		ff := strings.Fields(l)
		if len(ff) >= 4 {
			if _, nw, err := net.ParseCIDR(ff[3]); err == nil {
				return nw.String(), "interface " + dev
			}
		}
	}
	return "", ""
}

func sshSessionPeers() []string {
	var r []string
	for _, p := range sshEffectivePorts() {
		for _, l := range sys.Lines(sys.Out("ss", "-Htn", "state", "established", "( sport = :"+p+" )")) {
			f := strings.Fields(l)
			if len(f) >= 4 {
				peer := f[len(f)-1]
				if i := strings.LastIndex(peer, ":"); i > 0 {
					peer = strings.Trim(peer[:i], "[]")
				}
				r = append(r, peer)
			}
		}
	}
	return r
}

func connectedOn(port string) bool {
	return sys.Out("ss", "-Htn", "state", "established", "( sport = :"+port+" )") != ""
}

func randomFreePort() string {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	for {
		p := strconv.Itoa(20000 + r.Intn(40001))
		if sys.Out("ss", "-Htln", "( sport = :"+p+" )") == "" {
			return p
		}
	}
}

func sshUsers(e *env.Env) []string {
	var u []string
	if su := os.Getenv("SUDO_USER"); su != "" && su != "root" {
		u = append(u, su)
	}
	for _, x := range strings.Split(e.O.SSHUsers, ",") {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		if x == "root" {
			sys.Die("--ssh-users: root must not be allowed to log in over ssh")
		}
		dup := false
		for _, y := range u {
			if y == x {
				dup = true
			}
		}
		if !dup {
			u = append(u, x)
		}
	}
	if len(u) == 0 {
		sys.Die("--ssh-harden needs at least one allowed user: run setup with sudo from your own account, or add users in setup (Hardening)")
	}
	return u
}

func sshCheckKeys(users []string) {
	var bad []string
	for _, name := range users {
		u, err := user.Lookup(name)
		if err != nil {
			sys.Die("ssh user '%s' does not exist", name)
		}
		ak := filepath.Join(u.HomeDir, ".ssh/authorized_keys")
		b, err := os.ReadFile(ak)
		if err != nil {
			if os.Geteuid() != 0 {
				sys.Warn("cannot read %s as a normal user (dry-run); the real run checks it", ak)
				continue
			}
			bad = append(bad, name+" ("+ak+" missing)")
			continue
		}
		has := false
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l != "" && !strings.HasPrefix(l, "#") {
				has = true
			}
		}
		if !has {
			bad = append(bad, name+" ("+ak+" has no keys)")
		}
	}
	if len(bad) > 0 {
		sys.Die("refusing to disable password login: no usable key for: %s. Add a public key first (ssh-copy-id).", strings.Join(bad, ", "))
	}
}

func sshRender(ports []string, users []string, phase int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by llm-provision (ssh phase %d). Change it with 'sudo llm-provision setup' (Hardening) instead of editing.\n", phase)
	for _, p := range ports {
		fmt.Fprintf(&b, "Port %s\n", p)
	}
	fmt.Fprintf(&b, `PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AllowUsers %s
MaxAuthTries 3
LoginGraceTime 20
X11Forwarding no
AllowTcpForwarding no
AllowAgentForwarding no
`, strings.Join(users, " "))
	return b.String()
}

var firewallRefresh bool

func sshHarden(e *env.Env) {
	sys.Step("SSH hardening")
	if !sys.Have("sshd") {
		sys.Die("sshd is not installed; install the OpenSSH server first")
	}
	svc := sshService()
	if svc == "" {
		sys.Die("could not find the ssh systemd service")
	}
	if sys.Quiet("systemctl", "is-active", "--quiet", "ssh.socket") {
		sys.Die("ssh.socket (socket activation) is active; the port would be set in the socket unit, not sshd_config. Not supported.")
	}
	users := sshUsers(e)
	sshCheckKeys(users)
	phase := sys.Atoi(sys.StateGet("ssh_phase"))
	port, oldPorts := sys.StateGet("ssh_port"), strings.Fields(sys.StateGet("ssh_old_ports"))
	var set []string
	newPhase := 1
	switch phase {
	case 0:
		port = randomFreePort()
		oldPorts = sshEffectivePorts()
		set = append(append([]string{}, oldPorts...), port)
		sys.Info("phase 1: sshd will listen on the old port(s) (%s) and the new port %s", strings.Join(oldPorts, " "), port)
	case 1:
		set = append(append([]string{}, oldPorts...), port)
		if connectedOn(port) {
			set, newPhase = []string{port}, 2
			sys.Info("phase 2: a session on port %s is connected; closing the old port(s) (%s)", port, strings.Join(oldPorts, " "))
		} else {
			sys.Info("phase 1 is already applied (new port %s). No session is connected on it, so the old port stays open.", port)
		}
	default:
		set, newPhase = []string{port}, 2
		sys.Info("hardening already complete (port %s); re-applying the settings", port)
	}
	set = uniqSortNum(set)
	conf := sshRender(set, users, newPhase)
	sshPortsPlanned = strings.Join(set, " ")
	if e.O.DryRun {
		sys.Dry("%s would contain:\n%s", paths.SSHDDropin, sys.Indent(conf, "    "))
		sys.Dry("sshd -t; check effective settings with sshd -T; systemctl reload %s", svc)
		return
	}
	prev, hadPrev := os.ReadFile(paths.SSHDDropin)
	restore := func() {
		if hadPrev == nil {
			_ = os.WriteFile(paths.SSHDDropin, prev, 0644)
		} else {
			os.Remove(paths.SSHDDropin)
		}
	}
	sys.EnsureDir(0755, "", filepath.Dir(paths.SSHDDropin))
	if err := os.WriteFile(paths.SSHDDropin, []byte(conf), 0644); err != nil {
		sys.Die("cannot write %s: %v", paths.SSHDDropin, err)
	}
	if o, err := exec.Command("sshd", "-t").CombinedOutput(); err != nil {
		restore()
		sys.Die("sshd -t rejected the configuration, previous state restored: %s", strings.TrimSpace(string(o)))
	}
	eff := sys.Out("sshd", "-T")
	got := uniqSortNum(func() []string {
		var p []string
		for _, l := range sys.Lines(eff) {
			if f := strings.Fields(l); len(f) == 2 && f[0] == "port" {
				p = append(p, f[1])
			}
		}
		return p
	}())
	if strings.Join(got, " ") != strings.Join(set, " ") || !strings.Contains(eff, "\npermitrootlogin no") || !strings.Contains(eff, "\npasswordauthentication no") {
		restore()
		sys.Die("the effective sshd settings differ from what was written (ports '%s' vs '%s'). Another sshd_config line (for example a Port in /etc/ssh/sshd_config) overrides the drop-in. Previous state restored.", strings.Join(got, " "), strings.Join(set, " "))
	}
	sys.Must("systemctl", "reload", svc)
	sys.StateSet("ssh_port", port)
	sys.StateSet("ssh_old_ports", strings.Join(oldPorts, " "))
	sys.StateSet("ssh_phase", strconv.Itoa(newPhase))
	sys.OK("sshd settings applied (ports: %s; users: %s)", strings.Join(set, " "), strings.Join(users, " "))
	h := sys.Hostname()
	if newPhase == 1 {
		fmt.Printf("\n  %sSSH port: %s%s   (saved in %s as ssh_port)\n", sys.CY, port, sys.C0, paths.StateFile)
		fmt.Printf("  1. From another terminal, log in:  ssh -p %s %s@%s\n", port, users[0], h)
		fmt.Printf("  2. From that session run:          sudo llm-provision setup --apply           (closes the old port)\n")
		fmt.Printf("  Until step 2 the old port(s) stay open.\n")
	} else {
		fmt.Printf("\n  %sSSH now listens only on port %s%s: ssh -p %s %s@%s\n", sys.CG, port, sys.C0, port, users[0], h)
		if sys.StateGet("firewall_enabled") == "yes" {
			firewallRefresh = true
		}
	}
}

func fwRender(cidrs string, ports []string) string {
	return fmt.Sprintf(`#!/usr/sbin/nft -f
# Managed by llm-provision. Only this table is touched; other nftables/iptables rules are left alone.
# Allows: loopback, replies to outgoing traffic, ping, IPv6 neighbour discovery, DHCP, and TCP ports %s from %s only.
table inet %s
delete table inet %s
table inet %s {
  chain input {
    type filter hook input priority 0; policy drop;
    ct state invalid drop
    ct state { established, related } accept
    iif lo accept
    meta l4proto ipv6-icmp accept
    ip protocol icmp icmp type { echo-request, destination-unreachable, time-exceeded, parameter-problem } accept
    udp sport 67 udp dport 68 accept
    udp sport 547 udp dport 546 accept
    ip saddr { %s } tcp dport { %s } ct state new accept
  }
}
`, strings.Join(ports, " "), cidrs, paths.FWTable, paths.FWTable, paths.FWTable, cidrs, strings.Join(ports, ", "))
}

// openPorts is the TCP port list of the firewall: the ssh ports, the Lemonade API when it listens on the LAN, and the
// dsh web UI when dsh is enabled.
func openPorts(e *env.Env, ssh []string) []string {
	ports := append([]string(nil), ssh...)
	if e.O.Listen == "lan" {
		ports = append(ports, strconv.Itoa(e.O.Port))
	}
	if e.O.DSH { // the dsh web UI listens on the LAN address
		ports = append(ports, strconv.Itoa(e.O.DSHPort))
	}
	return uniqSortNum(ports)
}

func firewallApply(e *env.Env) {
	sys.Step("Firewall (nftables)")
	if !e.O.DryRun && !sys.Have("nft") {
		e.OS.PkgInstall("nftables")
	}
	cidrs, src := lanDetect(e)
	if cidrs == "" {
		sys.Die("could not detect the LAN (no default route or address). Set lan_cidr in %s, e.g. \"10.0.0.0/24\".", e.O.ConfigFile)
	}
	sys.Info("LAN: %s (source: %s)", cidrs, src)
	ports := sshEffectivePorts()
	if sshPortsPlanned != "" {
		ports = strings.Fields(sshPortsPlanned)
	}
	ports = openPorts(e, ports)
	sys.Info("TCP ports open to %s: %s", cidrs, strings.Join(ports, " "))
	for _, peer := range sshSessionPeers() {
		if strings.Contains(peer, ":") || strings.HasPrefix(peer, "127.") || peer == "" {
			continue
		}
		if !ipInCIDRs(peer, strings.ReplaceAll(cidrs, " ", "")) {
			if e.O.DryRun {
				sys.Warn("(dry-run) the real run would STOP here: an ssh session is connected from %s, outside %s. Add its network to lan_cidr in %s.", peer, cidrs, e.O.ConfigFile)
				continue
			}
			sys.Die("an ssh session is connected from %s, which is outside %s; applying the firewall would cut it. Add its network to lan_cidr in %s (comma-separated, e.g. 192.168.1.0/24,192.168.100.0/24).", peer, cidrs, e.O.ConfigFile)
		}
	}
	rules := fwRender(cidrs, ports)
	if e.O.DryRun {
		sys.Dry("rules that would be loaded (%s):\n%s", paths.FWFile, sys.Indent(rules, "    "))
		sys.Dry("write %s, nft -c -f, nft -f, confirm within 30 s, systemctl enable llm-provisioner-firewall.service", paths.FWUnit)
		return
	}
	if !sys.IsTerminal(os.Stdin) {
		sys.Die("the firewall needs a terminal to confirm that the connection still works (run setup in a terminal)")
	}
	tmp, _ := os.CreateTemp("", "llmprov-fw-*.nft")
	tmp.WriteString(rules)
	tmp.Close()
	defer os.Remove(tmp.Name())
	if o, err := exec.Command("nft", "-c", "-f", tmp.Name()).CombinedOutput(); err != nil {
		sys.Die("nft rejected the generated rules (nothing loaded): %s", strings.TrimSpace(string(o)))
	}
	if o, err := exec.Command("nft", "-f", tmp.Name()).CombinedOutput(); err != nil {
		sys.Die("loading the rules failed: %s", strings.TrimSpace(string(o)))
	}
	sys.OK("rules are live (not yet persistent)")
	{
		ans := make(chan string, 1)
		go func() {
			ans <- sys.ReadLine("  Still connected? Type 'yes' within 30 s to keep the rules (otherwise they are removed): ")
		}()
		r := ""
		select {
		case r = <-ans:
		case <-time.After(30 * time.Second):
			fmt.Println()
		}
		if r != "yes" {
			_ = exec.Command("nft", "delete", "table", "inet", paths.FWTable).Run()
			sys.Die("not confirmed: firewall removed, nothing persisted")
		}
	}
	sys.EnsureDir(0755, "", paths.HardenDir)
	sys.WriteFile(paths.FWFile, rules, 0644, "")
	nft, _ := exec.LookPath("nft")
	sys.WriteFile(paths.FWUnit, fmt.Sprintf(`[Unit]
Description=llm-provisioner nftables rules (table inet %s)
Wants=network-pre.target
Before=network-pre.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s -f %s
ExecStop=-%s delete table inet %s

[Install]
WantedBy=multi-user.target
`, paths.FWTable, nft, paths.FWFile, nft, paths.FWTable), 0644, "")
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", "llm-provisioner-firewall.service")
	sys.StateSet("firewall_enabled", "yes")
	sys.OK("firewall persistent (llm-provisioner-firewall.service). Remove it with: systemctl disable --now llm-provisioner-firewall.service")
}

func Requested(e *env.Env) bool { return e.O.Firewall || e.O.SSHHarden }

func Run(e *env.Env) {
	firewallRefresh, sshPortsPlanned = false, ""
	if e.O.SSHHarden {
		sshHarden(e)
	}
	if e.O.Firewall || firewallRefresh {
		firewallApply(e)
	}
}

func Cmd(e *env.Env) {
	if !e.O.DryRun {
		sys.NeedRoot("harden")
	}
	e.HW.DetectOS()
	e.OS.Preflight()
	if !Requested(e) {
		sys.Die("nothing to do: pass --firewall and/or --ssh-harden")
	}
	Run(e)
}

func Verify(v *sys.Checker) {
	if sys.FileExists(paths.SSHDDropin) {
		eff := sys.Out("sshd", "-T")
		if strings.Contains(eff, "\npermitrootlogin no") && strings.Contains(eff, "\npasswordauthentication no") {
			v.Pass("sshd: root login and passwords off, ports: %s", strings.Join(sshEffectivePorts(), " "))
		} else {
			v.Warn("sshd hardening drop-in exists but the effective settings differ (run as root?)")
		}
		if sys.StateGet("ssh_phase") == "1" {
			v.Warn("ssh phase 1: old port(s) still open (%s); finish with: sudo llm-provision setup --apply from a session on the new port", sys.StateGet("ssh_old_ports"))
		}
	} else {
		v.Pass("sshd hardening not enabled (opt-in: setup, Hardening)")
	}
	if sys.FileExists(paths.FWFile) {
		if sys.Quiet("nft", "list", "table", "inet", paths.FWTable) {
			v.Pass("firewall: table inet %s is loaded", paths.FWTable)
		} else {
			v.Fail("firewall file exists but table inet %s is not loaded (systemctl status llm-provisioner-firewall)", paths.FWTable)
		}
	} else {
		v.Pass("firewall not enabled (opt-in: setup, Hardening)")
	}
}
