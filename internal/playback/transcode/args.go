// Package transcode builds FFmpeg command lines for HLS streams and finds out
// which hardware encoders work on this machine.
//
// Every stream is cut into chunks that start on a video keyframe:
//
//   - remux (video copied): one chunk per keyframe interval of the source,
//     taken from the file's keyframe index;
//   - transcode: keyframes are forced every SegmentSeconds, counted from the
//     start of the file, so chunks have the same boundaries whichever point
//     FFmpeg is restarted from after a seek.
//
// Timestamps are kept from the source (-copyts, starting at zero), so a
// chunk made by a restarted FFmpeg fits the playlist exactly.
package transcode

import (
	"fmt"
	"strconv"
	"strings"

	"muncher/internal/playback/decision"
)

// SegmentSeconds is the length of a transcoded HLS segment.
const SegmentSeconds = 6

// TimestampOffset is added to every output timestamp. Encoder priming
// (AAC) and B-frames give the first packets slightly negative times, which
// fragmented MP4 cannot store; a constant shift keeps every run on the same
// clock, and players align to the first chunk they load.
const TimestampOffset = 1.0

// Backend is a video encoding method.
type Backend string

const (
	Software     Backend = "software"
	NVENC        Backend = "nvenc"
	QSV          Backend = "qsv"
	VAAPI        Backend = "vaapi"
	VideoToolbox Backend = "videotoolbox"
	AMF          Backend = "amf"     // AMD on Windows
	V4L2         Backend = "v4l2m2m" // ARM boards' video codecs (Raspberry Pi and the like)
)

// Hardware is the encoder to use, on which device, and what it can decode.
type Hardware struct {
	Backend Backend
	// Device is the render node for VA-API and Quick Sync on Linux.
	Device string
	// Index is the CUDA device number (NVIDIA) or the Windows display
	// adapter number (Quick Sync and AMF on Windows).
	Index int
	// D3D11 opens Quick Sync through the Windows adapter Index instead of a
	// render node.
	D3D11 bool
	// DeviceID and Name say which device this is (Device.ID, Device.Name).
	DeviceID string
	Name     string
	// ToneMap: the device turns HDR into SDR itself (Quick Sync and Intel's
	// VA-API natively, others through libplacebo on VulkanDevice, the
	// device's Vulkan number, which also gets Dolby Vision's colours right).
	ToneMap      bool
	VulkanDevice string
	// Decode lists source codecs the hardware decodes ("h264", "hevc",
	// "hevc10", "av1"); others are decoded in software and uploaded.
	Decode map[string]bool
}

// Job is one FFmpeg run producing HLS chunks.
type Job struct {
	Input string
	Plan  decision.Plan
	Src   decision.Source
	// Start is where FFmpeg starts, in seconds from the file start: a chunk
	// boundary. StartChunk is that chunk's number.
	Start      float64
	StartChunk int
	// StartLength is that chunk's length (0 if unknown): copied video is
	// sought a little past Start, never as far as the next chunk.
	StartLength float64
	OutDir      string // chunks, init.mp4 and FFmpeg's own playlist go here
	// ExternalSubtitle is the file of a subtitle to burn that is not in
	// the video file (only picture formats are burned; text goes to WebVTT).
	ExternalSubtitle string
}

// Args returns FFmpeg's arguments (without the program name).
func Args(j Job, hw Hardware) []string {
	a := []string{"-hide_banner", "-nostdin", "-nostats", "-loglevel", "error", "-y"}
	p := j.Plan
	transcode := p.Video != nil && j.Src.Video != nil
	if !transcode {
		hw = Hardware{Backend: Software}
	}
	burn := p.Subtitle.Mode == decision.SubBurn
	hwDecode := transcode && hw.Backend != Software && canDecode(hw, j.Src.Video)
	placebo := transcode && usePlacebo(hw, p.Video, burn, hwDecode)

	if transcode {
		a = append(a, hwInit(hw, hwDecode, placebo)...)
	}
	// Seek before opening the input: fast, and for copied video it lands on
	// the keyframe the chunk starts with.
	if j.Start > 0 {
		at := j.Start
		if !transcode && j.Src.Video != nil {
			at += copySeekAhead(j.StartLength)
		}
		a = append(a, "-ss", secs(at))
	}
	a = append(a, "-copyts", "-start_at_zero", "-fflags", "+genpts", "-analyzeduration", "20M", "-probesize", "20M")
	if hwDecode {
		a = append(a, hwDecoder(hw, j.Src.Video)...)
	}
	a = append(a, "-i", j.Input)
	extSub := burn && p.Subtitle.Index < 0 && j.ExternalSubtitle != ""
	if extSub {
		if j.Start > 0 {
			a = append(a, "-ss", secs(j.Start))
		}
		a = append(a, "-i", j.ExternalSubtitle)
	}

	// Streams.
	if transcode {
		chain := videoFilters(j, hw, hwDecode, placebo)
		if burn {
			sub := fmt.Sprintf("[0:%d]", p.Subtitle.Index)
			if extSub {
				sub = "[1:0]"
			}
			a = append(a, "-filter_complex", chain.withOverlay(j.Src.Video.Index, sub, p.Video), "-map", "[v]")
		} else {
			a = append(a, "-map", fmt.Sprintf("0:%d", j.Src.Video.Index))
			if f := chain.simple(); f != "" {
				a = append(a, "-vf", f)
			}
		}
	} else if j.Src.Video != nil {
		a = append(a, "-map", fmt.Sprintf("0:%d", j.Src.Video.Index))
	}
	if p.Audio.Index >= 0 {
		a = append(a, "-map", fmt.Sprintf("0:%d", p.Audio.Index))
	}
	a = append(a, "-sn", "-dn", "-map_metadata", "-1", "-map_chapters", "-1")

	// Video.
	switch {
	case transcode:
		a = append(a, encoder(hw, p.Video)...)
	case j.Src.Video != nil:
		a = append(a, "-c:v", "copy")
		if j.Src.Video.Codec == "hevc" {
			a = append(a, "-tag:v", "hvc1") // Apple players need hvc1 in fMP4
		}
	}

	// Audio.
	if p.Audio.Index >= 0 {
		if p.Audio.Copy {
			a = append(a, "-c:a", "copy")
			if transcode && j.Start > 0 {
				// The seek lands on the keyframe before Start. Converted video
				// is cut exactly at Start, but copied audio would begin at that
				// keyframe, seconds earlier. Players align the stream to its
				// earliest packet, so the whole stream (and its subtitles) would
				// run that much off, starting with seconds of silence.
				a = append(a, "-copypriorss:a", "0")
			}
		} else {
			a = append(a, "-c:a", "aac", "-ac", strconv.Itoa(p.Audio.Channels), "-b:a", strconv.FormatInt(p.Audio.Bitrate, 10))
		}
	}

	// HLS output: fMP4 chunks, one per keyframe interval. Copied video has
	// the source's keyframes; transcodes have keyframes only where they are
	// forced (every SegmentSeconds). A tiny hls_time makes FFmpeg cut at
	// every keyframe, so chunk numbers do not depend on where it started.
	a = append(a,
		"-avoid_negative_ts", "disabled",
		"-output_ts_offset", secs(TimestampOffset),
		"-max_muxing_queue_size", "4096",
		"-f", "hls",
		"-hls_time", "0.001",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_flags", "temp_file+independent_segments",
		// Keep the source clock in each fragment's decode time, so chunks
		// from a restarted FFmpeg land where the playlist says.
		"-hls_segment_options", "movflags=+frag_discont",
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-start_number", strconv.Itoa(j.StartChunk),
		"-hls_segment_filename", j.OutDir+"/c%d.m4s",
		j.OutDir+"/ffmpeg.m3u8",
	)
	return a
}

// copySeekAhead is how far past a keyframe to ask FFmpeg to seek so that
// copied video starts on that keyframe. For video with B-frames in
// containers without PTS seeking (Matroska, AVI, ...) FFmpeg seeks 3/23 s
// before the time asked; asked for the keyframe itself it would start at
// the one before, a whole chunk early, and players would run that much
// ahead of the picture (subtitles early by as much). Without B-frames it
// seeks to the time asked, which still lies inside the chunk.
func copySeekAhead(chunk float64) float64 {
	ahead := 3.0/23 + 0.002
	if chunk > 0 && ahead > chunk/2 {
		ahead = chunk / 2
	}
	return ahead
}

func secs(s float64) string { return strconv.FormatFloat(s, 'f', 3, 64) }

func canDecode(hw Hardware, v *decision.Video) bool {
	if hw.Backend == VideoToolbox {
		return true // VideoToolbox falls back to software decoding on its own
	}
	key := v.Codec
	if v.Codec == "hevc" && v.BitDepth > 8 {
		key = "hevc10"
	}
	// Dolby Vision profile 5 needs special colour handling: decode in software.
	if v.HDR == "Dolby Vision" {
		return false
	}
	return hw.Decode[key]
}

// hwDecoder names the decoder where FFmpeg would otherwise pick one that
// cannot use the hardware: its own AV1 decoder rather than dav1d, and the
// V4L2 decoders of ARM boards.
func hwDecoder(hw Hardware, v *decision.Video) []string {
	if hw.Backend == V4L2 {
		return []string{"-c:v", v.Codec + "_v4l2m2m"}
	}
	if v.Codec == "av1" {
		return []string{"-c:v", "av1"}
	}
	return nil
}

// usePlacebo: HDR is turned into SDR with libplacebo on the device's Vulkan
// (it tone maps nothing else natively). On VA-API it needs the frames to stay
// on the device all the way, so not with burnt-in subtitles.
func usePlacebo(hw Hardware, out *decision.VideoOut, burn, hwDecode bool) bool {
	if out == nil || !out.ToneMap || hw.VulkanDevice == "" {
		return false
	}
	switch hw.Backend {
	case NVENC, AMF:
		return true
	case VAAPI:
		return hwDecode && !burn
	}
	return false
}

func hwInit(hw Hardware, decode, placebo bool) []string {
	dev := hw.Device
	if dev == "" {
		dev = "/dev/dri/renderD128"
	}
	adapter := "d3d11va=dx:" + strconv.Itoa(hw.Index)
	vulkan := "vulkan=vk:" + hw.VulkanDevice
	switch hw.Backend {
	case NVENC:
		cuda := "cuda=cu:" + strconv.Itoa(hw.Index)
		if placebo {
			// libplacebo works on the Vulkan device; NVENC takes its frames
			// from system memory.
			a := []string{"-init_hw_device", cuda, "-init_hw_device", vulkan, "-filter_hw_device", "vk"}
			if decode {
				a = append(a, "-hwaccel", "cuda", "-hwaccel_device", "cu", "-hwaccel_output_format", "cuda")
			}
			return a
		}
		if decode {
			return []string{"-init_hw_device", cuda, "-filter_hw_device", "cu", "-hwaccel", "cuda", "-hwaccel_output_format", "cuda"}
		}
		return []string{"-init_hw_device", cuda, "-filter_hw_device", "cu"}
	case QSV:
		a := []string{"-init_hw_device", "vaapi=va:" + dev, "-init_hw_device", "qsv=qs@va", "-filter_hw_device", "qs"}
		if hw.D3D11 {
			a = []string{"-init_hw_device", adapter, "-init_hw_device", "qsv=qs@dx", "-filter_hw_device", "qs"}
		}
		if decode {
			a = append(a, "-hwaccel", "qsv", "-hwaccel_output_format", "qsv")
		}
		return a
	case AMF:
		// AMF encodes frames from system memory; the adapter decodes.
		a := []string{"-init_hw_device", adapter}
		if placebo {
			a = append(a, "-init_hw_device", vulkan, "-filter_hw_device", "vk")
		}
		if decode {
			a = append(a, "-hwaccel", "d3d11va", "-hwaccel_device", "dx", "-hwaccel_output_format", "d3d11")
		}
		return a
	case VAAPI:
		a := []string{"-init_hw_device", "vaapi=va:" + dev, "-filter_hw_device", "va"}
		if placebo {
			// Vulkan on the same device, sharing the decoded frames.
			a = []string{"-init_hw_device", "vaapi=va:" + dev, "-init_hw_device", "vulkan=vk@va", "-filter_hw_device", "vk"}
		}
		if decode && placebo {
			a = append(a, "-hwaccel", "vaapi", "-hwaccel_device", "va", "-hwaccel_output_format", "vaapi")
		} else if decode {
			a = append(a, "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi")
		}
		return a
	case VideoToolbox:
		return []string{"-hwaccel", "videotoolbox"}
	}
	return nil
}

// chain is the video filter graph split into the part before subtitles are
// drawn (on CPU frames) and the part that uploads to the encoder.
type chain struct {
	cpu    []string // filters on system-memory frames, ending at the output size
	upload []string // after the CPU part: back to the GPU for the encoder
}

func (c chain) simple() string {
	return strings.Join(append(append([]string{}, c.cpu...), c.upload...), ",")
}

// withOverlay draws a picture subtitle, scaled to the output size, on the
// CPU frames, then uploads them.
func (c chain) withOverlay(videoIndex int, sub string, out *decision.VideoOut) string {
	v := strings.Join(c.cpu, ",")
	if v == "" {
		v = "null"
	}
	g := fmt.Sprintf("[0:%d]%s[base];%sscale=%d:%d[sub];[base][sub]overlay=eof_action=pass:repeatlast=0", videoIndex, v, sub, out.Width, out.Height)
	if len(c.upload) > 0 {
		g += "," + strings.Join(c.upload, ",")
	}
	return g + "[v]"
}

// tonemapCPU converts HDR (PQ or HLG) to SDR BT.709 with zscale.
var tonemapCPU = []string{
	"zscale=t=linear:npl=100", "format=gbrpf32le", "zscale=p=bt709",
	"tonemap=tonemap=hable:desat=0", "zscale=t=bt709:m=bt709:r=tv", "format=yuv420p",
}

// placeboFilter scales and turns HDR (and Dolby Vision, with its own colour
// data) into SDR BT.709 with libplacebo on the Vulkan device.
func placeboFilter(out *decision.VideoOut, format string) string {
	return fmt.Sprintf("libplacebo=w=%d:h=%d:format=%s:colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=tv"+
		":tonemapping=auto:apply_dolbyvision=1", out.Width, out.Height, format)
}

func videoFilters(j Job, hw Hardware, hwDecode, placebo bool) chain {
	out := j.Plan.Video
	src := j.Src.Video
	w, h := strconv.Itoa(out.Width), strconv.Itoa(out.Height)
	scaled := out.Width != src.Width || out.Height != src.Height
	burn := j.Plan.Subtitle.Mode == decision.SubBurn
	var c chain

	if placebo {
		switch hw.Backend {
		case NVENC:
			// Scaled on the GPU first, so only the output size crosses to
			// Vulkan; NVENC then encodes from system memory.
			if hwDecode {
				f := dlFormat(src)
				c.cpu = []string{"scale_cuda=" + w + ":" + h + ":format=" + f, "hwdownload", "format=" + f}
			}
			c.cpu = append(c.cpu, placeboFilter(out, "yuv420p"))
			return c
		case AMF:
			if hwDecode {
				c.cpu = []string{"hwdownload", "format=" + dlFormat(src)}
			}
			c.cpu = append(c.cpu, placeboFilter(out, "yuv420p"))
			return c
		case VAAPI:
			// The frames stay on the device: mapped to Vulkan and back.
			c.cpu = []string{"hwmap=derive_device=vulkan", "format=vulkan", placeboFilter(out, "nv12"),
				"hwmap=derive_device=vaapi", "format=vaapi"}
			return c
		}
	}

	switch hw.Backend {
	case NVENC:
		if hwDecode {
			if out.ToneMap || burn {
				// Scale on the GPU, then finish on the CPU (no CUDA tone
				// mapping in stock FFmpeg).
				fmtGPU := "nv12"
				if src.BitDepth > 8 {
					fmtGPU = "p010le"
				}
				c.cpu = []string{"scale_cuda=" + w + ":" + h + ":format=" + fmtGPU, "hwdownload", "format=" + fmtGPU}
				if out.ToneMap {
					c.cpu = append(c.cpu, tonemapCPU...)
				} else {
					c.cpu = append(c.cpu, "format=yuv420p")
				}
				c.upload = []string{"hwupload_cuda"}
				return c
			}
			c.cpu = []string{"scale_cuda=" + w + ":" + h + ":format=nv12"}
			return c
		}
		c.cpu = cpuScale(out, scaled)
		c.upload = []string{"hwupload_cuda"}
		return c
	case QSV:
		if hwDecode && !burn {
			vpp := "vpp_qsv=w=" + w + ":h=" + h + ":format=nv12"
			if out.ToneMap {
				vpp += ":tonemap=1"
			}
			c.cpu = []string{vpp}
			return c
		}
		if hwDecode {
			c.cpu = []string{"hwdownload", "format=" + dlFormat(src)}
		}
		c.cpu = append(c.cpu, cpuScale(out, scaled)...)
		c.upload = []string{"hwupload=extra_hw_frames=64", "format=qsv"}
		return c
	case VAAPI:
		if hwDecode && !burn {
			var f []string
			if out.ToneMap {
				f = append(f, "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709")
			}
			f = append(f, "scale_vaapi=w="+w+":h="+h+":format=nv12")
			c.cpu = f
			return c
		}
		if hwDecode {
			c.cpu = []string{"hwdownload", "format=" + dlFormat(src)}
		}
		c.cpu = append(c.cpu, cpuScale(out, scaled)...)
		c.upload = []string{"format=nv12", "hwupload"}
		return c
	case AMF:
		if hwDecode {
			c.cpu = []string{"hwdownload", "format=" + dlFormat(src)}
		}
		c.cpu = append(c.cpu, cpuScale(out, scaled)...)
		return c
	}
	// Software, VideoToolbox and V4L2 encode from system memory (V4L2's
	// decoders also give system-memory frames).
	c.cpu = cpuScale(out, scaled)
	return c
}

func dlFormat(v *decision.Video) string {
	if v.BitDepth > 8 {
		return "p010le"
	}
	return "nv12"
}

func cpuScale(out *decision.VideoOut, scaled bool) []string {
	var f []string
	if out.ToneMap {
		if scaled {
			// Tone map at the smaller size: far cheaper for 4K sources.
			f = append(f, fmt.Sprintf("zscale=w=%d:h=%d", out.Width, out.Height))
		}
		return append(f, tonemapCPU...)
	}
	if scaled {
		f = append(f, fmt.Sprintf("scale=%d:%d:flags=bicubic", out.Width, out.Height))
	}
	return append(f, "format=yuv420p")
}

func encoder(hw Hardware, out *decision.VideoOut) []string {
	rate := strconv.FormatInt(out.Bitrate, 10)
	maxrate := strconv.FormatInt(out.Bitrate*3/2, 10)
	bufsize := strconv.FormatInt(out.Bitrate*2, 10)
	// Keyframes every SegmentSeconds, never anywhere else. The expression's
	// t counts from where this run started, which is always a multiple of
	// SegmentSeconds from the file start, so runs agree on the boundaries.
	keys := fmt.Sprintf("expr:gte(t,n_forced*%d)", SegmentSeconds)
	var a []string
	switch hw.Backend {
	case NVENC:
		a = []string{"-c:v", "h264_nvenc", "-preset", "p4", "-tune", "hq", "-rc", "vbr", "-profile:v", "high",
			"-forced-idr", "1", "-no-scenecut", "1", "-g", "9999"}
	case QSV:
		a = []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-profile:v", "high", "-look_ahead", "0",
			"-forced_idr", "1", "-g", "9999"}
	case VAAPI:
		a = []string{"-c:v", "h264_vaapi", "-rc_mode", "VBR", "-profile:v", "high", "-g", "9999"}
	case VideoToolbox:
		a = []string{"-c:v", "h264_videotoolbox", "-profile:v", "high", "-realtime", "1", "-allow_sw", "1", "-g", "9999"}
	case AMF:
		a = []string{"-c:v", "h264_amf", "-usage", "transcoding", "-quality", "speed", "-rc", "vbr_peak", "-profile:v", "high",
			"-bf", "0", "-g", "9999"}
	case V4L2:
		a = []string{"-c:v", "h264_v4l2m2m", "-pix_fmt", "yuv420p", "-g", "9999"}
	default:
		a = []string{"-c:v", "libx264", "-preset", "veryfast", "-profile:v", "high", "-pix_fmt", "yuv420p",
			"-x264-params", "scenecut=0:open_gop=0", "-g", "9999"}
	}
	return append(a, "-b:v", rate, "-maxrate", maxrate, "-bufsize", bufsize, "-force_key_frames", keys)
}
