package osimage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type ISOMeta struct {
	Distro   string `json:"distro"`
	Version  string `json:"version"`
	Arch     string `json:"arch"`
	Checksum string `json:"checksum"`
}

func DetectDistro(isoPath string, mountPoint string) (*ISOMeta, error) {
	meta := &ISOMeta{}
	checksum, err := computeSHA256(isoPath)
	if err == nil {
		meta.Checksum = checksum
	}

	entries, err := os.ReadDir(mountPoint)
	if err != nil {
		return meta, nil
	}

	dirMap := make(map[string]bool)
	for _, e := range entries {
		dirMap[strings.ToLower(e.Name())] = e.IsDir()
	}

	if _, ok := dirMap[".disk"]; ok {
		meta.Distro = "ubuntu"
		if b, err := os.ReadFile(filepath.Join(mountPoint, ".disk", "info")); err == nil {
			meta.Version = parseUbuntuVersion(string(b))
		}
	} else if _, ok := dirMap["ubuntu"]; ok {
		meta.Distro = "ubuntu"
	} else if _, ok := dirMap["debian"]; ok {
		meta.Distro = "debian"
		if b, err := os.ReadFile(filepath.Join(mountPoint, "debian", "cdrom")); err == nil {
			meta.Version = parseDebianVersion(string(b))
		}
	} else if _, ok := dirMap["centos"]; ok || hasKey(dirMap, "centosstream") {
		meta.Distro = "centos"
		if b, err := os.ReadFile(filepath.Join(mountPoint, ".treeinfo")); err == nil {
			meta.Version = parseTreeInfoVersion(string(b))
		}
	} else if _, ok := dirMap["rocky"]; ok {
		meta.Distro = "rocky"
	} else if _, ok := dirMap["almalinux"]; ok {
		meta.Distro = "almalinux"
	} else if _, ok := dirMap["vmware"]; ok || hasESXIFiles(entries) {
		meta.Distro = "esxi"
		meta.Version = detectESXIVersion(entries)
	} else if hasWindowsFiles(entries) {
		meta.Distro = "windows"
	} else if _, ok := dirMap["live"]; ok {
		meta.Distro = "live"
	} else if _, ok := dirMap["sysresccd"]; ok {
		meta.Distro = "systemrescue"
	}

	// RHEL 家族兜底：真实 CentOS/Rocky/Alma ISO 根目录没有 <distro> 目录，
	// 但都有 .treeinfo（[general] 段带 name/family/version/arch）
	var tiArch string
	if meta.Distro == "" {
		if b, err := os.ReadFile(filepath.Join(mountPoint, ".treeinfo")); err == nil {
			meta.Distro, meta.Version, tiArch = parseTreeinfoGeneral(string(b))
		}
	}

	if tiArch != "" {
		meta.Arch = tiArch
	} else {
		meta.Arch = detectArch(mountPoint, entries, meta.Distro)
	}
	return meta, nil
}

// parseTreeinfoGeneral 解析 .treeinfo 的 [general] 段，返回发行版/版本/架构（归一化为 amd64/arm64）
func parseTreeinfoGeneral(s string) (distro, version, arch string) {
	var name, family string
	inGeneral := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inGeneral = line == "[general]"
			continue
		}
		if !inGeneral {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "name":
			name = strings.TrimSpace(v)
		case "family":
			family = strings.TrimSpace(v)
		case "version":
			version = strings.TrimSpace(v)
		case "arch":
			arch = strings.TrimSpace(v)
		}
	}
	id := strings.ToLower(name + " " + family)
	switch {
	case strings.Contains(id, "centos"):
		distro = "centos"
	case strings.Contains(id, "rocky"):
		distro = "rocky"
	case strings.Contains(id, "alma"):
		distro = "almalinux"
	case strings.Contains(id, "fedora"):
		distro = "fedora"
	case strings.Contains(id, "red hat") || strings.Contains(id, "rhel"):
		distro = "rhel"
	case strings.Contains(id, "openeuler"):
		distro = "openeuler"
	case strings.Contains(id, "kylin"):
		distro = "kylin"
	case strings.Contains(id, "anolis"):
		distro = "anolis"
	case strings.Contains(id, "uos"):
		distro = "uos"
	}
	switch arch {
	case "x86_64":
		arch = "amd64"
	case "aarch64":
		arch = "arm64"
	default:
		arch = ""
	}
	return
}

func hasKey(m map[string]bool, key string) bool {
	_, ok := m[key]
	return ok
}

func computeSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func parseUbuntuVersion(s string) string {
	parts := strings.SplitN(strings.TrimSpace(s), " ", 2)
	if len(parts) > 1 {
		return parts[1]
	}
	return strings.TrimSpace(s)
}

func parseDebianVersion(s string) string {
	return strings.TrimSpace(s)
}

func parseTreeInfoVersion(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "version=") {
			return strings.TrimPrefix(line, "version=")
		}
	}
	return ""
}

func hasESXIFiles(entries []fs.DirEntry) bool {
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if n == "s.v00" || n == "c.gz" || strings.HasPrefix(n, "vmware-") {
			return true
		}
	}
	return false
}

func detectESXIVersion(entries []fs.DirEntry) string {
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if strings.HasPrefix(n, "vmware-esx-") || strings.HasPrefix(n, "vmware-vmvisor-") {
			return strings.TrimPrefix(strings.TrimPrefix(n, "vmware-esx-"), "vmware-vmvisor-")
		}
	}
	return ""
}

func hasWindowsFiles(entries []fs.DirEntry) bool {
	for _, e := range entries {
		n := strings.ToUpper(e.Name())
		if n == "AUTORUN.INF" || n == "SOURCES" && e.IsDir() {
			return true
		}
	}
	return false
}

func detectArch(mountPoint string, entries []fs.DirEntry, distro string) string {
	if distro == "ubuntu" || distro == "debian" {
		if d, err := os.ReadDir(filepath.Join(mountPoint, "casper")); err == nil {
			for _, e := range d {
				if strings.Contains(e.Name(), "amd64") || strings.Contains(e.Name(), "x86_64") {
					return "amd64"
				}
				if strings.Contains(e.Name(), "arm64") || strings.Contains(e.Name(), "aarch64") {
					return "arm64"
				}
			}
		}
	}
	if distro == "windows" {
		for _, e := range entries {
			if strings.ToLower(e.Name()) == "sources" && e.IsDir() {
				if _, err := os.Stat(filepath.Join(mountPoint, "sources", "boot.wim")); err == nil {
					return "amd64"
				}
			}
		}
	}
	return "amd64"
}

// MountISO mounts an ISO and returns the actual accessible mount path.
// On Linux: mountPoint is used directly and returned as-is.
// On Windows: Mount-DiskImage mounts to a virtual drive letter; that path is returned.
func MountISO(src, mountPoint string) (string, error) {
	if err := os.MkdirAll(mountPoint, 0755); err != nil {
		return "", fmt.Errorf("create mount point: %w", err)
	}
	if runtime.GOOS == "windows" {
		return mountWindowsISO(src)
	}
	if err := mountLinuxISO(src, mountPoint); err != nil {
		return "", err
	}
	return mountPoint, nil
}

func mountLinuxISO(src, mountPoint string) error {
	cmd := exec.Command("mount", "-o", "loop,ro", src, mountPoint)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// absWindowsPath 把（可能是相对路径的）ISO/目录路径转为绝对路径。
// Windows 的 Mount-DiskImage/Dismount-DiskImage 要求绝对路径，传相对路径会报
// HRESULT 0x80070003「系统找不到指定的路径」，即使该文件确实存在。
func absWindowsPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", p, err)
	}
	return filepath.Clean(abs), nil
}

// windowsISOPSPrefix 让 Windows 下的挂载命令出错时返回非零退出码，
// 并以 UTF-8 输出错误信息（避免中文系统默认编码导致日志乱码）。
const windowsISOPSPrefix = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding = [System.Text.Encoding]::UTF8; `

func psErrorMessage(errOut, stdOut []byte, err error) string {
	msg := strings.TrimSpace(string(errOut))
	if msg == "" {
		msg = strings.TrimSpace(string(stdOut))
	}
	if msg == "" {
		msg = err.Error()
	}
	return msg
}

func mountWindowsISO(src string) (string, error) {
	absSrc, err := absWindowsPath(src)
	if err != nil {
		return "", fmt.Errorf("mount iso on windows: %w", err)
	}
	// 同一 ISO 重复调用 Mount-DiskImage 会在 Windows 上挂出多个光驱盘符（F:、G: …）；
	// 若已经挂载则直接复用现有盘符，避免重复挂载与后续卸载互相干扰。
	// Get-DiskImage 在多重挂载时会返回数组，需用 @() 归一化后显式判断 Attached。
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		windowsISOPSPrefix+`$iso = $env:PXELAB_ISO_PATH; $attached = @(Get-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Where-Object { $_.Attached }); if ($attached.Count -eq 0) { $attached = @(Mount-DiskImage -ImagePath $iso -StorageType ISO -Access ReadOnly -PassThru) }; ($attached[0] | Get-Volume).DriveLetter`)
	cmd.Env = append(os.Environ(), "PXELAB_ISO_PATH="+absSrc)
	hideWindow(cmd)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("mount iso on windows: %s", psErrorMessage(errBuf.Bytes(), out.Bytes(), err))
	}
	driveLetter := strings.TrimSpace(out.String())
	if i := strings.IndexByte(driveLetter, '\n'); i >= 0 {
		driveLetter = strings.TrimSpace(driveLetter[:i])
	}
	driveLetter = strings.ToUpper(strings.TrimSpace(driveLetter))
	if len(driveLetter) != 1 || driveLetter[0] < 'A' || driveLetter[0] > 'Z' {
		return "", fmt.Errorf("mount iso on windows: unexpected drive letter %q", driveLetter)
	}
	return driveLetter + `:\`, nil
}

// UnmountISO dismounts an ISO.
// On Windows: dismounts by the original ISO source path.
// On Linux: unmounts by mount point.
func UnmountISO(mountPoint, isoPath string) error {
	if runtime.GOOS == "windows" {
		return unmountWindowsISO(isoPath)
	}
	return unmountLinuxISO(mountPoint)
}

func unmountLinuxISO(mountPoint string) error {
	cmd := exec.Command("umount", mountPoint)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// windowsISOUnmountSnippet 卸载 ISO 并等待其完全 detach。
// 同一 ISO 可能被挂载多次（Windows 允许多个 CD-ROM 盘符），Dismount-DiskImage 每次只卸一个，
// 因此循环卸载直到 Attached 全部消失；若本就未挂载则直接成功（幂等，便于清理陈旧的 mount_point）。
const windowsISOUnmountSnippet = `$iso = $env:PXELAB_ISO_PATH
for ($i = 0; $i -lt 8; $i++) {
    $attached = @(Get-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Where-Object { $_.Attached })
    if ($attached.Count -eq 0) { break }
    Dismount-DiskImage -ImagePath $iso -ErrorAction Stop | Out-Null
    Start-Sleep -Milliseconds 300
}
$left = @(Get-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Where-Object { $_.Attached })
if ($left.Count -gt 0) { throw "failed to dismount ISO: $($left.Count) mount(s) still attached" }
`

// unmountWindowsISO 卸载 ISO。
// 不能把 os.Stderr 直接交给子进程：PxeLab 以无控制台方式（GUI / Start-Process 隐藏窗口）运行时
// os.Stderr 是无效句柄，Go 的 fork/exec 会立即失败并返回 "The request is not supported"，
// 导致卸载接口 500。这里与 mount/extract 一致，用 buffer 捕获输出并回传错误信息。
func unmountWindowsISO(isoPath string) error {
	absPath, err := absWindowsPath(isoPath)
	if err != nil {
		return fmt.Errorf("unmount iso on windows: %w", err)
	}
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		windowsISOPSPrefix+windowsISOUnmountSnippet)
	cmd.Env = append(os.Environ(), "PXELAB_ISO_PATH="+absPath)
	hideWindow(cmd)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("unmount iso on windows: %s", psErrorMessage(errBuf.Bytes(), out.Bytes(), err))
	}
	return nil
}

func ValidateISO(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("cannot open: %w", err)
	}
	defer f.Close()

	buf := make([]byte, 0x8001+6)
	if _, err := f.Read(buf); err != nil {
		return fmt.Errorf("cannot read header: %w", err)
	}
	isoMagic := string(buf[1:6])
	if isoMagic != "CD001" {
		magic2 := string(buf[0x8001 : 0x8001+5])
		if magic2 != "CD001" {
			return fmt.Errorf("not a valid ISO 9660 image")
		}
	}
	return nil
}

func ExtractISO(src, dest string) error {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return fmt.Errorf("create dest dir: %w", err)
	}
	if runtime.GOOS == "windows" {
		return extractWindowsISO(src, dest)
	}
	return extractLinuxISO(src, dest)
}

func extractLinuxISO(src, dest string) error {
	cmd := exec.Command("7z", "x", src, fmt.Sprintf("-o%s", dest), "-y")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("extract iso with 7z: %w", err)
	}
	return nil
}

func extractWindowsISO(src, dest string) error {
	absSrc, err := absWindowsPath(src)
	if err != nil {
		return fmt.Errorf("extract iso on windows: %w", err)
	}
	absDest, err := absWindowsPath(dest)
	if err != nil {
		return fmt.Errorf("extract iso on windows: %w", err)
	}
	// 先复用已挂载的 ISO（避免 Mount-DiskImage 重复挂出多个光驱盘符）；
	// try/finally 保证复制失败时仍卸载本次挂载的 ISO。
	psCmd := windowsISOPSPrefix + `
$iso = $env:PXELAB_ISO_PATH
$mountedHere = $false
$att = @(Get-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Where-Object { $_.Attached })
if ($att.Count -gt 0) {
    $img = $att[0]
} else {
    $img = Mount-DiskImage -ImagePath $iso -StorageType ISO -Access ReadOnly -PassThru
    $mountedHere = $true
}
try {
    $letter = ($img | Get-Volume).DriveLetter
    if (-not $letter) { throw 'no drive letter returned' }
    $drv = $letter + ':\'
    Copy-Item -Path "$drv*" -Destination $env:PXELAB_DEST_PATH -Recurse -Force
} finally {
    if ($mountedHere) {
        for ($i = 0; $i -lt 8; $i++) {
            $a = @(Get-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Where-Object { $_.Attached })
            if ($a.Count -eq 0) { break }
            Dismount-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Out-Null
            Start-Sleep -Milliseconds 300
        }
    }
}`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psCmd)
	cmd.Env = append(os.Environ(), "PXELAB_ISO_PATH="+absSrc, "PXELAB_DEST_PATH="+absDest)
	hideWindow(cmd)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("extract iso on windows: %s", psErrorMessage(errBuf.Bytes(), out.Bytes(), err))
	}
	// 防御：目标目录为空视为失败
	if entries, _ := os.ReadDir(dest); len(entries) == 0 {
		return fmt.Errorf("extract iso on windows: destination is empty")
	}
	return nil
}

func FindKernelInitrd(mountPoint string, distro string) (kernel string, initrd string) {
	switch distro {
	case "ubuntu":
		kernel = filepath.Join(mountPoint, "casper", "vmlinuz")
		initrd = filepath.Join(mountPoint, "casper", "initrd")
		if _, err := os.Stat(kernel); err != nil {
			kernel = filepath.Join(mountPoint, "install", "vmlinuz")
			initrd = filepath.Join(mountPoint, "install", "initrd.gz")
		}
		if _, err := os.Stat(kernel); err != nil {
			// Clonezilla 等 live 系：live/vmlinuz + live/initrd.img
			kernel = filepath.Join(mountPoint, "live", "vmlinuz")
			initrd = filepath.Join(mountPoint, "live", "initrd.img")
		}
	case "debian":
		kernel = filepath.Join(mountPoint, "install", "amd64", "linux")
		initrd = filepath.Join(mountPoint, "install", "amd64", "initrd.gz")
	case "centos", "rocky", "almalinux", "fedora", "rhel", "openeuler", "kylin", "anolis", "uos":
		kernel = filepath.Join(mountPoint, "images", "pxeboot", "vmlinuz")
		initrd = filepath.Join(mountPoint, "images", "pxeboot", "initrd.img")
	case "esxi":
		kernel = filepath.Join(mountPoint, "mboot.c32")
		initrd = ""
	case "systemrescue":
		kernel = filepath.Join(mountPoint, "sysresccd", "boot", "x86_64", "vmlinuz")
		initrd = filepath.Join(mountPoint, "sysresccd", "boot", "x86_64", "sysresccd.img")
	case "windows":
		// Windows ISO 采用 wimboot 引导：kernel 为 wimboot 二进制（由 PxeLab
		// 自身提供 /netboot/menu/wimboot），Windows 基础目录即挂载/提取根。
		// 因此这里不返回 kernel/initrd 对，字段留空由上层按 wds 类型映射。
		kernel = ""
		initrd = ""
	default:
		kernel = filepath.Join(mountPoint, "casper", "vmlinuz")
		initrd = filepath.Join(mountPoint, "casper", "initrd")
	}
	return
}

// FindKernelInitrdFallback 不依赖发行版的通用兜底：按常见布局逐对尝试，kernel 存在即返回
func FindKernelInitrdFallback(mountPoint string) (kernel string, initrd string) {
	candidates := [][2]string{
		{"casper/vmlinuz", "casper/initrd"},
		{"live/vmlinuz", "live/initrd.img"},
		{"boot/vmlinuz", "boot/initrd.img"},
		{"images/pxeboot/vmlinuz", "images/pxeboot/initrd.img"},
		{"sysresccd/boot/x86_64/vmlinuz", "sysresccd/boot/x86_64/sysresccd.img"},
	}
	for _, c := range candidates {
		k := filepath.Join(mountPoint, filepath.FromSlash(c[0]))
		if _, err := os.Stat(k); err == nil {
			i := filepath.Join(mountPoint, filepath.FromSlash(c[1]))
			if _, err := os.Stat(i); err != nil {
				i = ""
			}
			return k, i
		}
	}
	return "", ""
}
