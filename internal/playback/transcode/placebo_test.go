package transcode

import (
	"context"
	"strings"
	"testing"

	"muncher/internal/playback/decision"
)

// The PCI device ids come with each device, for finding its Vulkan device.
func TestDiscoverPCIIDs(t *testing.T) {
	root := fakeSys(t, map[string]string{
		"sys/class/drm/renderD128/device/vendor": "0x8086\n",
		"sys/class/drm/renderD128/device/device": "0x4680\n",
	})
	smi := func(context.Context, string, ...string) ([]byte, error) {
		return []byte("00000000:01:00.0, 0x220410DE, NVIDIA GeForce RTX 3090\n"), nil
	}
	got := System{Root: root, Run: smi}.Linux(context.Background())
	if len(got) != 2 || got[0].PCIDevice != "4680" || got[1].PCIDevice != "2204" {
		t.Fatalf("got %+v", got)
	}
	if d, _ := parseAdapter("Using device 10de:2204 (NVIDIA GeForce RTX 3090).", 0); d.PCIDevice != "2204" {
		t.Fatalf("adapter: %+v", d)
	}
}

// ARM boards' memory-to-memory codecs make one V4L2 device; a webcam does not.
func TestDiscoverV4L2(t *testing.T) {
	root := fakeSys(t, map[string]string{
		"sys/class/video4linux/video0/name":  "unicam-image\n",
		"sys/class/video4linux/video10/name": "bcm2835-codec-decode\n",
		"sys/class/video4linux/video11/name": "bcm2835-codec-encode\n",
	})
	got := System{Root: root}.Linux(context.Background())
	if len(got) != 1 || got[0].ID != "v4l2" || got[0].Backends[0] != V4L2 ||
		got[0].Name != "V4L2 video codec (bcm2835-codec-decode, bcm2835-codec-encode)" {
		t.Fatalf("got %+v", got)
	}
	cam := fakeSys(t, map[string]string{"sys/class/video4linux/video0/name": "HD Webcam C920\n"})
	if got := (System{Root: cam}).Linux(context.Background()); len(got) != 0 {
		t.Fatalf("a webcam counted: %+v", got)
	}
}

const vulkanLog = `[Vulkan @ 0x55d5] GPU listing:
[Vulkan @ 0x55d5]     0: Intel(R) UHD Graphics 770 (ADL-S GT1) (integrated) (0x4680)
[Vulkan @ 0x55d5]     1: NVIDIA GeForce RTX 3090 (discrete) (0x2204)
[Vulkan @ 0x55d5]     2: llvmpipe (LLVM 19.1.7, 256 bits) (software) (0x0)
[Vulkan @ 0x55d5] Device 1 selected: NVIDIA GeForce RTX 3090 (discrete) (0x2204)`

func TestVulkanMatch(t *testing.T) {
	vk := parseVulkan(vulkanLog)
	if len(vk) != 3 || vk[1].name != "NVIDIA GeForce RTX 3090" || vk[1].kind != "discrete" || vk[1].deviceID != "2204" || vk[2].kind != "software" {
		t.Fatalf("parsed %+v", vk)
	}
	devices := []Device{
		{ID: "nvidia:0000:01:00.0", Name: "NVIDIA GeForce RTX 3090", PCIDevice: "2204"},
		{ID: "dri:renderD128", Name: "Intel UHD Graphics 770", PCIDevice: "4680"},
		{ID: "v4l2", Name: "V4L2 video codec (x)"},
	}
	matchVulkan(devices, vk)
	if devices[0].Vulkan != "1" || devices[1].Vulkan != "0" || devices[2].Vulkan != "" {
		t.Fatalf("matched %+v", devices)
	}
	// Only a software renderer: no Vulkan for anyone.
	only := []Device{{ID: "x", Name: "llvmpipe (LLVM 19.1.7, 256 bits)"}}
	matchVulkan(only, vk)
	if only[0].Vulkan != "" {
		t.Fatal("software Vulkan used")
	}
}

// With a Vulkan device, HDR is tone mapped by libplacebo on the GPU instead
// of zscale on the processor; Dolby Vision (decoded in software) too.
func TestPlaceboPipelines(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	audio := []decision.Audio{{Index: 1, Codec: "aac", Channels: 2, Default: true}}
	hdr := decision.Source{Container: "mkv", Audio: audio,
		Video: &decision.Video{Index: 0, Codec: "hevc", Width: 3840, Height: 2160, BitDepth: 10, HDR: "HDR10"}}
	dv := decision.Source{Container: "mkv", Audio: audio,
		Video: &decision.Video{Index: 0, Codec: "hevc", Width: 3840, Height: 2160, BitDepth: 10, HDR: "Dolby Vision"}}
	dec := map[string]bool{"h264": true, "hevc": true, "hevc10": true}
	cases := []struct {
		name string
		src  decision.Source
		hw   Hardware
		want []string
		not  []string
	}{
		{"nvenc", hdr, Hardware{Backend: NVENC, Decode: dec, VulkanDevice: "1"},
			[]string{"vulkan=vk:1", "-filter_hw_device vk", "-hwaccel_device cu",
				"scale_cuda=1920:1080:format=p010le,hwdownload,format=p010le,libplacebo=w=1920:h=1080:format=yuv420p", "h264_nvenc"},
			[]string{"zscale", "hwupload_cuda"}},
		{"nvenc dolby vision", dv, Hardware{Backend: NVENC, Decode: dec, VulkanDevice: "1"},
			[]string{"libplacebo=w=1920:h=1080:format=yuv420p", "apply_dolbyvision=1"},
			[]string{"zscale", "-hwaccel cuda"}},
		{"amf", hdr, Hardware{Backend: AMF, Decode: dec, VulkanDevice: "0"},
			[]string{"d3d11va=dx:0", "vulkan=vk:0", "hwdownload,format=p010le,libplacebo", "h264_amf"}, []string{"zscale"}},
		{"vaapi", hdr, Hardware{Backend: VAAPI, Device: "/dev/dri/renderD128", Decode: dec, VulkanDevice: "0"},
			[]string{"vulkan=vk@va", "-filter_hw_device vk", "hwmap=derive_device=vulkan,format=vulkan,libplacebo=w=1920:h=1080:format=nv12",
				"hwmap=derive_device=vaapi,format=vaapi", "h264_vaapi"},
			[]string{"zscale", "tonemap_vaapi"}},
		{"no vulkan: the processor", hdr, Hardware{Backend: NVENC, Decode: dec}, []string{"zscale"}, []string{"libplacebo"}},
	}
	for _, c := range cases {
		plan := decision.Decide(c.src, chrome, decision.Request{AudioIndex: -1})
		args := strings.Join(Args(Job{Input: "/m/in.mkv", Plan: plan, Src: c.src, OutDir: "/tmp/s"}, c.hw), " ")
		for _, w := range c.want {
			if !strings.Contains(args, w) {
				t.Errorf("%s: no %q in\n%s", c.name, w, args)
			}
		}
		for _, n := range c.not {
			if strings.Contains(args, n) {
				t.Errorf("%s: %q in\n%s", c.name, n, args)
			}
		}
	}
	// SDR sources never use libplacebo.
	sdr := decision.Source{Container: "mkv", Audio: audio, Video: &decision.Video{Index: 0, Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8}}
	plan := decision.Decide(sdr, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	hw := Hardware{Backend: NVENC, Decode: dec, VulkanDevice: "1"}
	if a := strings.Join(Args(Job{Input: "/m/in.mkv", Plan: plan, Src: sdr, OutDir: "/tmp/s"}, hw), " "); strings.Contains(a, "vulkan") {
		t.Fatalf("Vulkan for SDR: %s", a)
	}
}

// For HDR, a device that tone maps itself goes before one that leaves it to
// the processor; for SDR the order stays.
func TestPickPrefersToneMappingForHDR(t *testing.T) {
	card := Hardware{Backend: NVENC, DeviceID: "card", Decode: map[string]bool{"hevc10": true}}
	igpu := Hardware{Backend: QSV, DeviceID: "igpu", Decode: map[string]bool{"hevc10": true}, ToneMap: true}
	opts := []Hardware{card, igpu}
	hdr := &decision.Video{Codec: "hevc", BitDepth: 10, HDR: "HDR10"}
	sdr := &decision.Video{Codec: "hevc", BitDepth: 10}
	same(t, "hdr", ids(Pick(opts, hdr, Policy{}, nil)), []string{"igpu/qsv", "card/nvenc", "software"})
	same(t, "sdr", ids(Pick(opts, sdr, Policy{}, nil)), []string{"card/nvenc", "igpu/qsv", "software"})
}

// V4L2: the board's decoder and encoder, frames in system memory.
func TestV4L2Args(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	src := decision.Source{Container: "mkv", Video: &decision.Video{Index: 0, Codec: "h264", Width: 1920, Height: 1080, BitDepth: 8},
		Audio: []decision.Audio{{Index: 1, Codec: "aac", Channels: 2, Default: true}}}
	plan := decision.Decide(src, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true, MaxBitrate: 3_000_000})
	hw := Hardware{Backend: V4L2, Decode: map[string]bool{"h264": true}}
	a := strings.Join(Args(Job{Input: "/m/in.mkv", Plan: plan, Src: src, OutDir: "/tmp/s"}, hw), " ")
	if !strings.Contains(a, "-c:v h264_v4l2m2m -i /m/in.mkv") || !strings.Contains(a, "-c:v h264_v4l2m2m -pix_fmt yuv420p") ||
		strings.Contains(a, "init_hw_device") {
		t.Fatalf("args: %s", a)
	}
}
