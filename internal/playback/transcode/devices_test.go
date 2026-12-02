package transcode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeSys builds a /sys, /proc and pci.ids tree under a temp directory.
func fakeSys(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const pciIDs = `# comment
8086  Intel Corporation
	4680  AlderLake-S GT1 [UHD Graphics 770]
	56a0  DG2 [Arc A770]
1002  Advanced Micro Devices, Inc. [AMD/ATI]
	164e  Raphael
10de  NVIDIA Corporation
	2504  GA106 [GeForce RTX 3060 Lite Hash Rate]
`

func TestDiscoverLinux(t *testing.T) {
	root := fakeSys(t, map[string]string{
		"sys/class/drm/renderD128/device/vendor":              "0x8086\n",
		"sys/class/drm/renderD128/device/device":              "0x4680\n",
		"sys/class/drm/renderD129/device/vendor":              "0x10de\n", // NVIDIA's node: found through nvidia-smi
		"sys/class/drm/renderD129/device/device":              "0x2504\n",
		"sys/class/drm/renderD130/device/vendor":              "0x8086\n",
		"sys/class/drm/renderD130/device/device":              "0x56a0\n",
		"sys/class/drm/renderD131/device/vendor":              "0x1002\n",
		"sys/class/drm/renderD131/device/device":              "0x164e\n",
		"sys/class/drm/renderD131/device/mem_info_vram_total": "536870912\n",
		"usr/share/hwdata/pci.ids":                            pciIDs,
	})
	smi := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		// Out of PCI order on purpose.
		return []byte("00000000:41:00.0, 0x25B210DE, NVIDIA RTX A2000\n00000000:01:00.0, 0x250410DE, NVIDIA GeForce RTX 3060\n"), nil
	}
	got := System{Root: root, Run: smi}.Linux(context.Background())
	want := []Device{
		{ID: "dri:renderD128", Name: "Intel UHD Graphics 770", Vendor: "intel", BuiltIn: true, Node: "/dev/dri/renderD128", Backends: []Backend{QSV, VAAPI}},
		{ID: "dri:renderD130", Name: "Intel Arc A770", Vendor: "intel", BuiltIn: false, Node: "/dev/dri/renderD130", Backends: []Backend{QSV, VAAPI}},
		{ID: "dri:renderD131", Name: "AMD Raphael", Vendor: "amd", BuiltIn: true, Node: "/dev/dri/renderD131", Backends: []Backend{VAAPI}},
		{ID: "nvidia:0000:01:00.0", Name: "NVIDIA GeForce RTX 3060", Vendor: "nvidia", Index: 0, Backends: []Backend{NVENC}},
		{ID: "nvidia:0000:41:00.0", Name: "NVIDIA RTX A2000", Vendor: "nvidia", Index: 1, Backends: []Backend{NVENC}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d devices: %+v", len(got), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.ID != w.ID || g.Name != w.Name || g.Vendor != w.Vendor || g.BuiltIn != w.BuiltIn || g.Node != w.Node || g.Index != w.Index ||
			len(g.Backends) != len(w.Backends) || g.Backends[0] != w.Backends[0] {
			t.Errorf("device %d:\n got  %+v\n want %+v", i, g, w)
		}
	}
}

// Without nvidia-smi, the driver's /proc entries name the cards.
func TestDiscoverNVIDIAWithoutSMI(t *testing.T) {
	root := fakeSys(t, map[string]string{
		"proc/driver/nvidia/gpus/0000:02:00.0/information": "Model: \t\t NVIDIA GeForce RTX 4070\nIRQ: 150\n",
	})
	none := func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("not found") }
	got := System{Root: root, Run: none}.Linux(context.Background())
	if len(got) != 1 || got[0].ID != "nvidia:0000:02:00.0" || got[0].Name != "NVIDIA GeForce RTX 4070" || got[0].BuiltIn {
		t.Fatalf("got %+v", got)
	}
}

func TestParseAdapter(t *testing.T) {
	cases := []struct {
		log     string
		vendor  string
		name    string
		builtIn bool
	}{
		{"[AVHWDeviceContext @ 0x1] Using device 10de:2504 (NVIDIA GeForce RTX 3060).", "nvidia", "NVIDIA GeForce RTX 3060", false},
		{"Using device 8086:4680 (Intel(R) UHD Graphics 770).", "intel", "Intel(R) UHD Graphics 770", true},
		{"Using device 8086:56a0 (Intel(R) Arc(TM) A770 Graphics).", "intel", "Intel(R) Arc(TM) A770 Graphics", false},
		{"Using device 1002:164e (AMD Radeon(TM) Graphics).", "amd", "AMD Radeon(TM) Graphics", true},
		{"Using device 1002:744c (AMD Radeon RX 7900 XTX).", "amd", "AMD Radeon RX 7900 XTX", false},
	}
	for _, c := range cases {
		d, ok := parseAdapter(c.log, 2)
		if !ok || d.Vendor != c.vendor || d.Name != c.name || d.BuiltIn != c.builtIn || d.ID != "adapter:2" || d.Index != 2 {
			t.Errorf("%q: %+v", c.log, d)
		}
	}
	if _, ok := parseAdapter("Failed to create Direct3D device", 0); ok {
		t.Error("a failure parsed as an adapter")
	}
}
