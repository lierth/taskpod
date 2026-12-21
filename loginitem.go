//go:build !web

package main

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

const taskpodLoginLabel = "com.lierth.taskpod"

// setHiddenLoginItem uses a LaunchAgent with --hidden on macOS because
// SMAppService login items do not reliably report WasOpenedAtLogin.
func setHiddenLoginItem(enabled bool) error {
	if runtime.GOOS != "darwin" {
		return mygo.App.SetOpenAtLogin(enabled)
	}
	path, err := loginAgentPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return mygo.App.SetOpenAtLogin(false)
	}
	bundlePath, ok := currentAppBundlePath()
	if !ok {
		return errors.New("开机自启动需要在打包后的 TaskPod.app 中启用")
	}
	// Remove the old SMAppService entry so the app is not started twice.
	if err := mygo.App.SetOpenAtLogin(false); err != nil {
		return fmt.Errorf("移除旧登录项失败: %w", err)
	}
	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/bin/open</string>
		<string>-a</string>
		<string>%s</string>
		<string>--args</string>
		<string>--hidden</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, taskpodLoginLabel, html.EscapeString(bundlePath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if existing, err := os.ReadFile(path); err == nil && string(existing) == content {
		return nil
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func loginAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", taskpodLoginLabel+".plist"), nil
}

func ensureHiddenLoginItem(launchAtLogin bool) {
	if runtime.GOOS != "darwin" || !launchAtLogin {
		return
	}
	if err := setHiddenLoginItem(true); err != nil {
		log.Printf("ensure login item: %v", err)
	}
}
