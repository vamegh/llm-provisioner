package imagemcp

import (
	"fmt"
	"os"

	"llm-provisioner/internal/env"
	"llm-provisioner/internal/paths"
	"llm-provisioner/internal/sys"
)

const (
	unitName = "llm-image-mcp.service"
	unitFile = "/etc/systemd/system/" + unitName
)

// Addr is where `llm-provision image-mcp` listens: every address when Lemonade listens on the LAN (as lemond does;
// the firewall limits it to the LAN), else 127.0.0.1.
func Addr(e *env.Env) string {
	host := "127.0.0.1"
	if e.O.Listen == "lan" {
		host = "0.0.0.0"
	}
	return fmt.Sprintf("%s:%d", host, e.O.ImageMCPPort)
}

// Install writes, enables and (re)starts llm-image-mcp.service. Called by setup when ComfyUI is on (Apply and
// Update). It runs as the comfyui user, which owns the output folder; the key comes from Lemonade's environment
// file, which systemd reads as root (the file is root:lemonade 640, so the comfyui user could not read it itself).
func Install(e *env.Env) {
	sys.Step("Image MCP server (ComfyUI models for the clients)")
	if e.O.DryRun {
		sys.Dry("write %s (llm-provision image-mcp on %s, user comfyui), enable and restart it", unitFile, Addr(e))
		return
	}
	sys.WriteFile(unitFile, fmt.Sprintf(`[Unit]
Description=Image MCP server: the ComfyUI models for OpenCode and dsh (llm-provision image-mcp)
Wants=comfyui.service
After=network-online.target comfyui.service lemond.service

[Service]
Type=simple
User=comfyui
Group=comfyui
EnvironmentFile=-%s
ExecStart=%s image-mcp
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`, paths.LemonadeEnv, paths.BinPath), 0644, "")
	writeSudoers()
	_ = sys.Run("systemctl", "daemon-reload")
	_ = sys.Run("systemctl", "enable", unitName)
	_ = sys.Run("systemctl", "restart", unitName) // a new binary, port or key
	sys.OK("image MCP server on http://%s/mcp (tools generate_image, generate_video, list_models; Bearer = the Lemonade API key)", Addr(e))
}

// Remove stops and removes llm-image-mcp.service (ComfyUI turned off). Nothing to do when it is not installed.
func Remove(e *env.Env) {
	if !sys.FileExists(unitFile) {
		return
	}
	if e.O.DryRun {
		sys.Dry("stop, disable and remove %s", unitName)
		return
	}
	_ = sys.Run("systemctl", "disable", "--now", unitName)
	_ = sys.Run("rm", "-f", unitFile, sudoersFile)
	_ = sys.Run("systemctl", "daemon-reload")
	sys.OK("image MCP server removed")
}

// sudoersFile lets the comfyui user (this server) move ComfyUI to a GPU, and nothing else: the two exact commands.
const sudoersFile = "/etc/sudoers.d/llm-image-mcp"

func writeSudoers() {
	rule := fmt.Sprintf("# Managed by llm-provision: the image MCP server moves ComfyUI to the GPU a model is set to.\n"+
		"comfyui ALL=(root) NOPASSWD: %[1]s comfyui use igpu, %[1]s comfyui use egpu\n", paths.BinPath)
	tmp := sudoersFile + ".new"
	sys.WriteFile(tmp, rule, 0440, "")
	if err := sys.Run("visudo", "-cqf", tmp); err != nil {
		_ = os.Remove(tmp)
		sys.Warn("sudoers rule for the image MCP server not written (visudo: %v): models set to the other GPU will not move ComfyUI", err)
		return
	}
	_ = os.Rename(tmp, sudoersFile)
}
