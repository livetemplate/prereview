package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// openBrowser opens link in the default browser of this machine. It refuses
// when nobody can be looking at this machine's screen: in an SSH session, or
// on Linux with no display. It does not wait for the browser.
func openBrowser(link string) error {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return errors.New("in an SSH session: no browser to open here")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", link)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display: no browser to open here")
		}
		cmd = exec.Command("xdg-open", link)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it; the browser outlives this command
	return nil
}
