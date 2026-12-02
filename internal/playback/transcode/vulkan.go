package transcode

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// vulkanDevice is a GPU as FFmpeg's Vulkan sees it.
type vulkanDevice struct {
	index    string
	name     string
	kind     string // discrete, integrated, virtual, software
	deviceID string // PCI device id, hex
}

// FFmpeg lists Vulkan's devices when it opens one:
// "[Vulkan @ 0x…]     0: NVIDIA GeForce RTX 3090 (discrete) (0x2204)".
var vulkanRE = regexp.MustCompile(`(?m)^\[Vulkan @ [^\]]+\]\s+(\d+): (.+) \(([a-z ]+)\) \(0x([0-9a-fA-F]+)\)\s*$`)

// vulkanDevices lists the Vulkan devices FFmpeg can use; none when the system
// has no Vulkan loader or driver.
func vulkanDevices(ctx context.Context, ffmpeg string) []vulkanDevice {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, _ := exec.CommandContext(c, ffmpeg, "-hide_banner", "-nostdin", "-v", "verbose", "-init_hw_device", "vulkan=vk",
		"-f", "lavfi", "-i", "nullsrc=s=16x16:d=0.04", "-f", "null", "-").CombinedOutput()
	return parseVulkan(string(raw))
}

func parseVulkan(log string) []vulkanDevice {
	var out []vulkanDevice
	for _, m := range vulkanRE.FindAllStringSubmatch(log, -1) {
		out = append(out, vulkanDevice{index: m[1], name: strings.TrimSpace(m[2]), kind: m[3], deviceID: strings.ToLower(m[4])})
	}
	return out
}

// matchVulkan gives each device its Vulkan device number: by PCI device id,
// else by name. Software renderers (llvmpipe) are never used: they would tone
// map on the processor.
func matchVulkan(devices []Device, vk []vulkanDevice) {
	used := map[string]bool{}
	for i := range devices {
		d := &devices[i]
		for _, v := range vk {
			if used[v.index] || v.kind == "software" || v.kind == "cpu" {
				continue
			}
			byID := d.PCIDevice != "" && strings.TrimLeft(v.deviceID, "0") == strings.TrimLeft(d.PCIDevice, "0")
			byName := d.PCIDevice == "" && strings.EqualFold(v.name, d.Name)
			if byID || byName {
				d.Vulkan, used[v.index] = v.index, true
				break
			}
		}
	}
}
