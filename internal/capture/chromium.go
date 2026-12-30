package capture

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// FindChromium returns the executable to use, or an error that says how to
// install or point to one.
func FindChromium(explicit string) (string, error) {
	return findChromium(explicit, os.Getenv, runtime.GOOS)
}

func findChromium(explicit string, getenv func(string) string, goos string) (string, error) {
	for _, c := range []struct{ path, origin string }{
		{explicit, "the configured browser"},
		{getenv("PIPER_CHROME"), "PIPER_CHROME"},
	} {
		if c.path == "" {
			continue
		}
		found, err := exec.LookPath(c.path)
		if err != nil {
			return "", fmt.Errorf("%s is not an executable: %w", c.origin, err)
		}
		return filepath.Abs(found)
	}
	for _, p := range candidates(goos, getenv) {
		if found, err := exec.LookPath(p); err == nil {
			return filepath.Abs(found)
		}
	}
	return "", errors.New("no Chromium or Chrome found: install one, or set PIPER_CHROME to its executable")
}

func candidates(goos string, getenv func(string) string) []string {
	var out []string
	switch goos {
	case "darwin":
		for _, root := range []string{"/Applications", filepath.Join(getenv("HOME"), "Applications")} {
			for _, app := range []string{"Google Chrome", "Chromium", "Google Chrome for Testing", "Microsoft Edge", "Brave Browser"} {
				out = append(out, filepath.Join(root, app+".app", "Contents", "MacOS", app))
			}
		}
		out = append(out, "chromium", "google-chrome")
	case "windows":
		for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
			root := getenv(env)
			if root == "" {
				continue
			}
			out = append(out,
				filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(root, "Chromium", "Application", "chrome.exe"),
				filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"))
		}
		out = append(out, "chrome.exe", "msedge.exe")
	default:
		out = []string{
			"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "chrome",
			"/opt/google/chrome/chrome", "/usr/lib/chromium/chromium", "/snap/bin/chromium",
			"microsoft-edge", "headless-shell",
		}
	}
	return out
}
