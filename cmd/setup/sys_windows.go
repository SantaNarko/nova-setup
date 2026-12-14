package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"novasetup/kit"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall`

func expand(s string) string {
	return os.Expand(strings.NewReplacer("%APPDATA%", "${APPDATA}", "%LOCALAPPDATA%", "${LOCALAPPDATA}", "%USERPROFILE%", "${USERPROFILE}").Replace(s), os.Getenv)
}

// hidden runs a program without a console window and waits for it
func hidden(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c.Run()
}

func runLine(line string, timeout time.Duration) error {
	c := exec.Command("cmd.exe")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000, CmdLine: `/c "` + line + `"`}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		_ = c.Process.Kill()
		return fmt.Errorf("timed out")
	}
}

// defaultDir is where the app goes: the folder of an earlier install, or %LOCALAPPDATA%\Programs\<Name>
func defaultDir(cfg kit.Config) string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey+`\`+cfg.ID, registry.QUERY_VALUE); err == nil {
		d, _, _ := k.GetStringValue("InstallLocation")
		k.Close()
		if d != "" {
			return d
		}
	}
	for _, o := range oldInstalls(cfg) {
		if o.dir != "" {
			return o.dir
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", cfg.Name)
}

type oldInstall struct {
	key, name, dir, quiet, uninst string
}

// oldInstalls finds installs of this app made by the old installers (NSIS / Inno Setup), for this user
func oldInstalls(cfg kit.Config) []oldInstall {
	names := append([]string{cfg.Name}, cfg.OldNames...)
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	subs, _ := k.ReadSubKeyNames(-1)
	var out []oldInstall
	for _, s := range subs {
		if s == cfg.ID {
			continue
		}
		sk, err := registry.OpenKey(k, s, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		dn, _, _ := sk.GetStringValue("DisplayName")
		match := false
		for _, n := range names {
			if dn == n || strings.HasPrefix(dn, n+" ") || strings.HasPrefix(dn, n+"_") {
				match = true
			}
		}
		if match {
			o := oldInstall{key: s, name: dn}
			o.dir, _, _ = sk.GetStringValue("InstallLocation")
			o.quiet, _, _ = sk.GetStringValue("QuietUninstallString")
			o.uninst, _, _ = sk.GetStringValue("UninstallString")
			if o.dir == "" && o.uninst != "" { // Inno Setup: the uninstaller lives in the app folder
				o.dir = filepath.Dir(strings.Trim(strings.Fields(o.uninst + " ")[0], `"`))
			}
			out = append(out, o)
		}
		sk.Close()
	}
	return out
}

// removeOld runs the old installer's own uninstaller quietly (it keeps the user's settings)
func removeOld(o oldInstall) {
	line := o.quiet
	if line == "" && o.uninst != "" {
		line = o.uninst
		if strings.Contains(strings.ToLower(line), "unins") {
			line += " /VERYSILENT /SUPPRESSMSGBOXES /NORESTART"
		} else {
			line += " /S"
		}
	}
	if line != "" {
		_ = runLine(line, 2*time.Minute)
		time.Sleep(time.Second)
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey+`\`+o.key)
}

// closeApp stops the app if it is running from the install folder
func closeApp(cfg kit.Config) {
	_ = hidden("taskkill.exe", "/F", "/T", "/IM", cfg.Exe)
	time.Sleep(700 * time.Millisecond)
}

func shortcut(lnk, target, dir, desc string) error {
	ps := fmt.Sprintf(`$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%s');$s.TargetPath='%s';$s.WorkingDirectory='%s';$s.IconLocation='%s,0';$s.Description='%s';$s.Save()`,
		psq(lnk), psq(target), psq(dir), psq(target), psq(desc))
	return hidden("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ps)
}

func psq(s string) string { return strings.ReplaceAll(s, "'", "''") }

func startMenuLink(cfg kit.Config) string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`, cfg.Name+".lnk")
}

func desktopLink(cfg kit.Config) string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		d = filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	}
	return filepath.Join(d, cfg.Name+".lnk")
}

func uninstallerName(cfg kit.Config) string { return "Uninstall " + cfg.Name + ".exe" }

func register(cfg kit.Config, dir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey+`\`+cfg.ID, registry.ALL_ACCESS)
	if err != nil {
		return err
	}
	defer k.Close()
	un := filepath.Join(dir, uninstallerName(cfg))
	exe := filepath.Join(dir, cfg.Exe)
	for n, v := range map[string]string{
		"DisplayName": cfg.Name, "DisplayVersion": cfg.Version, "Publisher": cfg.Publisher,
		"DisplayIcon": exe + ",0", "InstallLocation": dir, "URLInfoAbout": cfg.URL,
		"UninstallString": `"` + un + `" --uninstall`, "QuietUninstallString": `"` + un + `" --uninstall /S`,
		"InstallDate": time.Now().Format("20060102"),
	} {
		if v != "" {
			_ = k.SetStringValue(n, v)
		}
	}
	_ = k.SetDWordValue("EstimatedSize", uint32(cfg.Size/1024))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	return nil
}

// launch starts the installed app as a normal program (not as a child of the installer)
func launch(path string) {
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(path))), 0,
		uintptr(unsafe.Pointer(u16(filepath.Dir(path)))), 1)
}

// pickFolder shows the Windows "choose a folder" box
func pickFolder(owner uintptr, title string) string {
	type browseInfo struct {
		Owner, Root    uintptr
		DisplayName    *uint16
		Title          *uint16
		Flags          uint32
		Fn, Param      uintptr
		Image          int32
	}
	buf := make([]uint16, 260)
	bi := browseInfo{Owner: owner, DisplayName: &buf[0], Title: u16(title), Flags: 0x0001 | 0x0040} // only folders, new style
	pidl, _, _ := pSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	path := make([]uint16, 1024)
	pSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0])))
	pCoTaskMemFree.Call(pidl)
	return windows.UTF16ToString(path)
}

// removeLater deletes a file (and its folder, if empty) a few seconds after this program exits
func removeLater(file string) {
	line := fmt.Sprintf(`ping -n 3 127.0.0.1 >nul & del /f /q "%s" & rmdir "%s"`, file, filepath.Dir(file))
	c := exec.Command("cmd.exe")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x00000008, CmdLine: `/c "` + line + `"`}
	_ = c.Start()
}

// file types: HKCU\Software\Classes\<ext> -> <ID>.<n>, with an open command
func progID(cfg kit.Config, i int) string { return fmt.Sprintf("%s.file%d", cfg.ID, i+1) }

func registerTypes(cfg kit.Config, dir string) {
	if len(cfg.FileTypes) == 0 {
		return
	}
	exe := filepath.Join(dir, cfg.Exe)
	for i, t := range cfg.FileTypes {
		id := progID(cfg, i)
		if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+t.Ext, registry.ALL_ACCESS); err == nil {
			_ = k.SetStringValue("", id)
			k.Close()
		}
		if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+id, registry.ALL_ACCESS); err == nil {
			_ = k.SetStringValue("", t.Name)
			k.Close()
		}
		if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+id+`\DefaultIcon`, registry.ALL_ACCESS); err == nil {
			_ = k.SetStringValue("", exe+",0")
			k.Close()
		}
		if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+id+`\shell\open\command`, registry.ALL_ACCESS); err == nil {
			_ = k.SetStringValue("", `"`+exe+`" "%1"`)
			k.Close()
		}
	}
	pSHChangeNotify.Call(0x08000000, 0, 0, 0)
}

func unregisterTypes(cfg kit.Config) {
	if len(cfg.FileTypes) == 0 {
		return
	}
	for i, t := range cfg.FileTypes {
		id := progID(cfg, i)
		for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, `\DefaultIcon`, ``} {
			_ = registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+id+sub)
		}
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+t.Ext, registry.ALL_ACCESS); err == nil {
			if v, _, _ := k.GetStringValue(""); v == id {
				_ = k.DeleteValue("")
			}
			k.Close()
		}
	}
	pSHChangeNotify.Call(0x08000000, 0, 0, 0)
}
