package transcode

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Device is one graphics device that can convert video: a card in a slot
// ("external") or the graphics part of the processor ("built-in").
type Device struct {
	// ID stays the same across restarts: "dri:renderD128" (a Linux render
	// node), "nvidia:0000:01:00.0" (a PCI address), "adapter:1" (a Windows
	// display adapter) or "videotoolbox".
	ID      string `json:"id"`
	Name    string `json:"name"`
	Vendor  string `json:"vendor"` // nvidia, intel, amd, apple or other
	BuiltIn bool   `json:"builtIn"`
	// Node is the render node used for VA-API and Quick Sync on Linux.
	Node string `json:"node,omitempty"`
	// Index is the CUDA device number (NVIDIA, in PCI order) or the
	// Windows display adapter number.
	Index int `json:"index"`
	// PCIDevice is the PCI device id ("2204"), which finds the device among
	// Vulkan's; Vulkan is its Vulkan device number for FFmpeg ("" when it has
	// none), used to tone map HDR with libplacebo.
	PCIDevice string `json:"pciDevice,omitempty"`
	Vulkan    string `json:"vulkan,omitempty"`
	// Backends are the ways to convert video on it, preferred first.
	Backends []Backend `json:"backends"`
}

// PCI vendor ids.
const (
	vendorNVIDIA = "10de"
	vendorIntel  = "8086"
	vendorAMD    = "1002"
)

func vendorName(id string) string {
	switch strings.ToLower(strings.TrimPrefix(id, "0x")) {
	case vendorNVIDIA:
		return "nvidia"
	case vendorIntel:
		return "intel"
	case vendorAMD:
		return "amd"
	}
	return "other"
}

// System is where discovery looks; tests point it at a fake tree.
type System struct {
	Root string // "/" normally: /sys, /dev and /proc are under it
	// Run runs a program and returns its standard output (nvidia-smi).
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (s System) path(p string) string { return filepath.Join(s.Root, p) }

func (s System) read(p string) string {
	b, err := os.ReadFile(s.path(p))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func runOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// Discover lists the graphics devices of this machine.
func Discover(ctx context.Context, ffmpeg string) []Device {
	switch runtime.GOOS {
	case "linux":
		return System{Root: "/", Run: runOutput}.Linux(ctx)
	case "windows":
		return windowsAdapters(ctx, ffmpeg)
	case "darwin":
		return []Device{{ID: "videotoolbox", Name: "Apple VideoToolbox", Vendor: "apple", BuiltIn: true, Backends: []Backend{VideoToolbox}}}
	}
	return nil
}

// Linux finds render nodes in /sys and NVIDIA cards through nvidia-smi or
// the driver's /proc entries.
func (s System) Linux(ctx context.Context) []Device {
	var out []Device
	nodes, _ := filepath.Glob(s.path("/sys/class/drm/renderD*"))
	sort.Strings(nodes)
	for _, n := range nodes {
		node := filepath.Base(n)
		base := "/sys/class/drm/" + node + "/device"
		vendor := vendorName(s.read(base + "/vendor"))
		if vendor == "nvidia" || vendor == "other" {
			continue // NVIDIA cards are found below; VA-API on them is not supported
		}
		devID := strings.TrimPrefix(s.read(base+"/device"), "0x")
		d := Device{ID: "dri:" + node, Vendor: vendor, Node: "/dev/dri/" + node, PCIDevice: strings.ToLower(devID)}
		switch vendor {
		case "intel":
			d.BuiltIn = !intelDiscrete(devID)
			d.Backends = []Backend{QSV, VAAPI}
		case "amd":
			// APUs have a small carve-out of memory; cards have their own.
			vram, _ := strconv.ParseInt(s.read(base+"/mem_info_vram_total"), 10, 64)
			d.BuiltIn = vram > 0 && vram < 2<<30
			d.Backends = []Backend{VAAPI}
		}
		d.Name = s.pciName(vendor, devID)
		out = append(out, d)
	}
	out = append(out, s.nvidia(ctx)...)
	if d, ok := s.v4l2(); ok {
		out = append(out, d)
	}
	return out
}

// v4l2 finds the memory-to-memory video codecs of ARM boards (Raspberry Pi
// and the like), which FFmpeg reaches through V4L2; they count as one device.
func (s System) v4l2() (Device, bool) {
	names, _ := filepath.Glob(s.path("/sys/class/video4linux/video*/name"))
	sort.Strings(names)
	var codecs []string
	for _, n := range names {
		name := s.read(strings.TrimPrefix(n, s.Root))
		low := strings.ToLower(name)
		codec := strings.Contains(low, "codec") || strings.Contains(low, "m2m") || strings.Contains(low, "encoder") ||
			strings.Contains(low, "decoder") || strings.HasSuffix(low, "-enc") || strings.HasSuffix(low, "-dec")
		if codec && !slices.Contains(codecs, name) {
			codecs = append(codecs, name)
		}
	}
	if len(codecs) == 0 {
		return Device{}, false
	}
	return Device{ID: "v4l2", Name: "V4L2 video codec (" + strings.Join(codecs, ", ") + ")", Vendor: "other", BuiltIn: true,
		Backends: []Backend{V4L2}}, true
}

// intelDiscrete: Intel Arc and Data Center cards (Alchemist, Battlemage).
func intelDiscrete(dev string) bool {
	v, err := strconv.ParseUint(dev, 16, 16)
	if err != nil {
		return false
	}
	return (v >= 0x5690 && v <= 0x56ff) || (v >= 0xe200 && v <= 0xe2ff) || (v >= 0x0bd0 && v <= 0x0bdb)
}

// pciName looks a device up in the system's PCI id list, if it has one.
func (s System) pciName(vendor, dev string) string {
	fallback := map[string]string{"intel": "Intel graphics", "amd": "AMD graphics"}[vendor] + " (" + dev + ")"
	vid := map[string]string{"intel": vendorIntel, "amd": vendorAMD}[vendor]
	for _, p := range []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids", "/usr/share/pci.ids"} {
		f, err := os.Open(s.path(p))
		if err != nil {
			continue
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		in := false
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' {
				continue
			}
			if line[0] != '\t' {
				in = strings.HasPrefix(line, vid+" ")
				continue
			}
			if in && strings.HasPrefix(line, "\t"+dev+" ") {
				name := strings.TrimSpace(line[len(dev)+2:])
				// "DG2 [Arc A770]" → "Arc A770"; "Alder Lake-S GT1 [UHD Graphics 730]" → "UHD Graphics 730"
				if m := regexp.MustCompile(`\[([^\]]+)\]`).FindStringSubmatch(name); m != nil {
					name = m[1]
				}
				brand := map[string]string{"intel": "Intel ", "amd": "AMD "}[vendor]
				return brand + name
			}
		}
		break
	}
	return fallback
}

// nvidia lists NVIDIA cards in PCI order, which is the CUDA order FFmpeg
// sees with CUDA_DEVICE_ORDER=PCI_BUS_ID (set for every FFmpeg it runs).
func (s System) nvidia(ctx context.Context) []Device {
	type card struct{ bus, name, dev string }
	var cards []card
	if s.Run != nil {
		if out, err := s.Run(ctx, "nvidia-smi", "--query-gpu=pci.bus_id,pci.device_id,name", "--format=csv,noheader"); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.SplitN(line, ",", 3)
				if len(f) == 3 {
					// pci.device_id is "0x220410DE": the device, then the vendor.
					dev := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f[1]), "0x"))
					if len(dev) == 8 {
						dev = dev[:4]
					}
					cards = append(cards, card{normalizeBus(f[0]), strings.TrimSpace(f[2]), dev})
				}
			}
		}
	}
	if len(cards) == 0 {
		dirs, _ := filepath.Glob(s.path("/proc/driver/nvidia/gpus/*"))
		for _, d := range dirs {
			name := "NVIDIA graphics"
			for _, line := range strings.Split(s.read(strings.TrimPrefix(d, s.Root)+"/information"), "\n") {
				if v, ok := strings.CutPrefix(line, "Model:"); ok {
					name = strings.TrimSpace(v)
				}
			}
			cards = append(cards, card{normalizeBus(filepath.Base(d)), name, ""})
		}
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].bus < cards[j].bus })
	out := make([]Device, 0, len(cards))
	for i, c := range cards {
		if !strings.HasPrefix(c.name, "NVIDIA") {
			c.name = "NVIDIA " + c.name
		}
		out = append(out, Device{ID: "nvidia:" + c.bus, Name: c.name, Vendor: "nvidia", Index: i, PCIDevice: c.dev, Backends: []Backend{NVENC}})
	}
	return out
}

// normalizeBus turns nvidia-smi's "00000000:01:00.0" into "0000:01:00.0".
func normalizeBus(b string) string {
	b = strings.ToLower(strings.TrimSpace(b))
	if parts := strings.SplitN(b, ":", 2); len(parts) == 2 && len(parts[0]) > 4 {
		b = parts[0][len(parts[0])-4:] + ":" + parts[1]
	}
	return b
}

// windowsAdapters opens each display adapter with FFmpeg's D3D11 device and
// reads the name FFmpeg reports ("Using device 10de:2504 (NVIDIA …)").
func windowsAdapters(ctx context.Context, ffmpeg string) []Device {
	var out []Device
	nvidia := 0
	for i := 0; i < 8; i++ {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		raw, err := exec.CommandContext(c, ffmpeg, "-hide_banner", "-nostdin", "-v", "verbose",
			"-init_hw_device", fmt.Sprintf("d3d11va=dx:%d", i), "-f", "lavfi", "-i", "nullsrc=s=16x16:d=0.04", "-f", "null", "-").CombinedOutput()
		cancel()
		d, ok := parseAdapter(string(raw), i)
		if !ok {
			if err != nil {
				break // no adapter with this number
			}
			continue
		}
		switch d.Vendor {
		case "nvidia":
			d.Index = nvidia // CUDA number: NVIDIA adapters in order
			nvidia++
			d.Backends = []Backend{NVENC}
		case "intel":
			d.Backends = []Backend{QSV}
		case "amd":
			d.Backends = []Backend{AMF}
		default:
			continue // Microsoft Basic Render Driver and the like
		}
		out = append(out, d)
	}
	return out
}

// The name runs to the last bracket of the line: "(Intel(R) UHD Graphics 770)."
var adapterRE = regexp.MustCompile(`Using device ([0-9a-fA-F]{4}):([0-9a-fA-F]{4}) \((.*)\)`)

func parseAdapter(log string, i int) (Device, bool) {
	m := adapterRE.FindStringSubmatch(log)
	if m == nil {
		return Device{}, false
	}
	vendor := vendorName(m[1])
	name := strings.TrimSpace(m[3])
	d := Device{ID: "adapter:" + strconv.Itoa(i), Name: name, Vendor: vendor, Index: i, PCIDevice: strings.ToLower(m[2])}
	switch vendor {
	case "intel":
		d.BuiltIn = !intelDiscrete(strings.ToLower(m[2])) && !strings.Contains(name, "Arc(TM) A") && !strings.Contains(name, "Arc(TM) B")
	case "amd":
		// Radeon graphics of a Ryzen processor carry no model number.
		d.BuiltIn = regexp.MustCompile(`(?i)^AMD Radeon\(TM\)( Graphics| Vega| \d{3}M)`).MatchString(name)
	}
	return d, true
}
