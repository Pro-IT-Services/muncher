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
	AMF          Backend = "amf" // AMD on Windows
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
	OutDir     string // chunks, init.mp4 and FFmpeg's own playlist go here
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

	if transcode {
		a = append(a, hwInit(hw, hwDecode)...)
	}
	// Seek before opening the input: fast, and for copied video it lands
	// exactly on the keyframe the chunk starts with.
	if j.Start > 0 {
		a = append(a, "-ss", secs(j.Start))
	}
	a = append(a, "-copyts", "-start_at_zero", "-fflags", "+genpts", "-analyzeduration", "20M", "-probesize", "20M")
	if hwDecode {
		a = append(a, hwDecoder(j.Src.Video.Codec)...)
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
		chain := videoFilters(j, hw, hwDecode)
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

// hwDecoder names FFmpeg's own decoder where another one would be picked
// first that cannot use the GPU (dav1d for AV1).
func hwDecoder(codec string) []string {
	if codec == "av1" {
		return []string{"-c:v", "av1"}
	}
	return nil
}

func hwInit(hw Hardware, decode bool) []string {
	dev := hw.Device
	if dev == "" {
		dev = "/dev/dri/renderD128"
	}
	adapter := "d3d11va=dx:" + strconv.Itoa(hw.Index)
	switch hw.Backend {
	case NVENC:
		cuda := "cuda=cu:" + strconv.Itoa(hw.Index)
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
		if decode {
			a = append(a, "-hwaccel", "d3d11va", "-hwaccel_device", "dx", "-hwaccel_output_format", "d3d11")
		}
		return a
	case VAAPI:
		a := []string{"-init_hw_device", "vaapi=va:" + dev, "-filter_hw_device", "va"}
		if decode {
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

func videoFilters(j Job, hw Hardware, hwDecode bool) chain {
	out := j.Plan.Video
	src := j.Src.Video
	w, h := strconv.Itoa(out.Width), strconv.Itoa(out.Height)
	scaled := out.Width != src.Width || out.Height != src.Height
	burn := j.Plan.Subtitle.Mode == decision.SubBurn
	var c chain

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
	// Software and VideoToolbox encode from system memory.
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
	default:
		a = []string{"-c:v", "libx264", "-preset", "veryfast", "-profile:v", "high", "-pix_fmt", "yuv420p",
			"-x264-params", "scenecut=0:open_gop=0", "-g", "9999"}
	}
	return append(a, "-b:v", rate, "-maxrate", maxrate, "-bufsize", bufsize, "-force_key_frames", keys)
}
