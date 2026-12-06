package tv.muncher.core.playback

import android.media.MediaCodecInfo.CodecProfileLevel
import tv.muncher.core.api.AudioCaps
import tv.muncher.core.api.DeviceProfile
import tv.muncher.core.api.VideoCaps

/** A hardware or software decoder the device reports (from MediaCodecList), reduced to what matters. */
data class DecoderInfo(
    val mime: String,
    /** MediaCodecInfo.CodecProfileLevel profile constants the decoder lists. */
    val profiles: List<Int> = emptyList(),
    /** MediaCodecInfo.CodecProfileLevel level constants the decoder lists (any profile). */
    val levels: List<Int> = emptyList(),
    val maxWidth: Int = 0,
    val maxHeight: Int = 0,
)

/**
 * What the screen and the audio output can do, and the decoders found. The tv and phone apps
 * collect this from Android (MediaCodecList, Display HDR types, Media3 AudioCapabilities); the
 * mapping to Muncher's [DeviceProfile] is here so it can be tested without a device.
 */
data class DeviceCapabilities(
    val decoders: List<DecoderInfo>,
    /** HDR10, HLG, HDR10+, Dolby Vision: what the screen shows. */
    val screenHdr: Set<String> = emptySet(),
    /** ffprobe audio codec names the audio output takes as a bitstream (ac3, eac3, truehd, dts). */
    val passthrough: Set<String> = emptySet(),
    val passthroughChannels: Int = 6,
    /** The screen's size; 0 for no limit. */
    val screenWidth: Int = 0,
    val screenHeight: Int = 0,
)

object ProfileBuilder {

    fun build(name: String, caps: DeviceCapabilities): DeviceProfile {
        val video = linkedMapOf<String, VideoCaps>()
        val audio = linkedMapOf<String, AudioCaps>()

        fun decoders(vararg mimes: String) = caps.decoders.filter { it.mime in mimes }
        fun widest(list: List<DecoderInfo>) = list.maxOfOrNull { it.maxWidth }?.takeIf { it > 0 }
        fun tallest(list: List<DecoderInfo>) = list.maxOfOrNull { it.maxHeight }?.takeIf { it > 0 }
        fun limit(decoder: Int?, screen: Int) = when {
            decoder == null -> screen.takeIf { it > 0 }
            screen <= 0 -> decoder
            else -> minOf(decoder, maxOf(screen, 3840))
        }

        decoders("video/avc").takeIf { it.isNotEmpty() }?.let { list ->
            val profiles = list.flatMap { it.profiles }
            video["h264"] = VideoCaps(
                maxLevel = list.flatMap { it.levels }.maxOfOrNull { avcLevel(it) }?.takeIf { it > 0 },
                maxBitDepth = if (CodecProfileLevel.AVCProfileHigh10 in profiles) 10 else 8,
                maxWidth = limit(widest(list), caps.screenWidth),
                maxHeight = limit(tallest(list), caps.screenHeight),
            )
        }

        val dolbyVision = decoders("video/dolby-vision").isNotEmpty() && "Dolby Vision" in caps.screenHdr
        decoders("video/hevc").takeIf { it.isNotEmpty() }?.let { list ->
            val profiles = list.flatMap { it.profiles }
            val main10 = profiles.any {
                it == CodecProfileLevel.HEVCProfileMain10 || it == CodecProfileLevel.HEVCProfileMain10HDR10 ||
                    it == CodecProfileLevel.HEVCProfileMain10HDR10Plus
            }
            video["hevc"] = VideoCaps(
                profiles = if (main10) listOf("Main", "Main 10") else listOf("Main"),
                maxLevel = list.flatMap { it.levels }.maxOfOrNull { hevcLevel(it) }?.takeIf { it > 0 },
                maxBitDepth = if (main10) 10 else 8,
                hdr = hdrList(caps.screenHdr, main10, dolbyVision),
                maxWidth = limit(widest(list), caps.screenWidth),
                maxHeight = limit(tallest(list), caps.screenHeight),
            )
        }

        decoders("video/x-vnd.on2.vp9").takeIf { it.isNotEmpty() }?.let { list ->
            val tenBit = list.flatMap { it.profiles }.any { it == CodecProfileLevel.VP9Profile2 || it == CodecProfileLevel.VP9Profile2HDR }
            video["vp9"] = VideoCaps(
                maxBitDepth = if (tenBit) 10 else 8,
                hdr = hdrList(caps.screenHdr, tenBit, false),
                maxWidth = limit(widest(list), caps.screenWidth),
                maxHeight = limit(tallest(list), caps.screenHeight),
            )
        }

        decoders("video/av01").takeIf { it.isNotEmpty() }?.let { list ->
            val tenBit = list.flatMap { it.profiles }.any {
                it == CodecProfileLevel.AV1ProfileMain10 || it == CodecProfileLevel.AV1ProfileMain10HDR10 ||
                    it == CodecProfileLevel.AV1ProfileMain10HDR10Plus
            }
            video["av1"] = VideoCaps(
                maxBitDepth = if (tenBit) 10 else 8,
                hdr = hdrList(caps.screenHdr, tenBit, false),
                maxWidth = limit(widest(list), caps.screenWidth),
                maxHeight = limit(tallest(list), caps.screenHeight),
            )
        }

        if (decoders("video/mpeg2").isNotEmpty()) video["mpeg2video"] = VideoCaps()

        // Audio the device decodes itself (it mixes down to what the speakers have) or passes
        // to a receiver.
        if (decoders("audio/mp4a-latm").isNotEmpty()) audio["aac"] = AudioCaps(8)
        if (decoders("audio/mpeg").isNotEmpty()) audio["mp3"] = AudioCaps()
        if (decoders("audio/opus").isNotEmpty()) audio["opus"] = AudioCaps(8)
        if (decoders("audio/flac").isNotEmpty()) audio["flac"] = AudioCaps(8)
        if (decoders("audio/vorbis").isNotEmpty()) audio["vorbis"] = AudioCaps(8)
        fun surround(codec: String, mime: String, decodedChannels: Int) {
            when {
                codec in caps.passthrough -> audio[codec] = AudioCaps(maxOf(caps.passthroughChannels, decodedChannels))
                decoders(mime).isNotEmpty() -> audio[codec] = AudioCaps(decodedChannels)
            }
        }
        surround("ac3", "audio/ac3", 6)
        surround("eac3", "audio/eac3", 8)
        surround("truehd", "audio/true-hd", 8)
        surround("dts", "audio/vnd.dts", 6)

        return DeviceProfile(
            name = name,
            containers = listOf("mp4", "mkv", "webm", "ts", "mov"),
            video = video,
            audio = audio,
            hlsVideo = listOf("h264", "hevc").filter { it in video },
            hlsAudio = listOf("aac", "ac3", "eac3").filter { it in audio },
            audioTrackSwitch = true,
            textSubtitles = true,
            imageSubtitles = true,
        )
    }

    private fun hdrList(screen: Set<String>, tenBit: Boolean, dolbyVision: Boolean): List<String>? {
        if (!tenBit) return null
        val list = buildList {
            if ("HDR10" in screen) add("HDR10")
            if ("HLG" in screen) add("HLG")
            if (dolbyVision) add("Dolby Vision")
        }
        return list.ifEmpty { null }
    }

    /** MediaCodec AVC level flag → ffprobe's level number (52 for 5.2). */
    fun avcLevel(flag: Int): Int = when (flag) {
        CodecProfileLevel.AVCLevel1, CodecProfileLevel.AVCLevel1b -> 10
        CodecProfileLevel.AVCLevel11 -> 11
        CodecProfileLevel.AVCLevel12 -> 12
        CodecProfileLevel.AVCLevel13 -> 13
        CodecProfileLevel.AVCLevel2 -> 20
        CodecProfileLevel.AVCLevel21 -> 21
        CodecProfileLevel.AVCLevel22 -> 22
        CodecProfileLevel.AVCLevel3 -> 30
        CodecProfileLevel.AVCLevel31 -> 31
        CodecProfileLevel.AVCLevel32 -> 32
        CodecProfileLevel.AVCLevel4 -> 40
        CodecProfileLevel.AVCLevel41 -> 41
        CodecProfileLevel.AVCLevel42 -> 42
        CodecProfileLevel.AVCLevel5 -> 50
        CodecProfileLevel.AVCLevel51 -> 51
        CodecProfileLevel.AVCLevel52 -> 52
        CodecProfileLevel.AVCLevel6 -> 60
        CodecProfileLevel.AVCLevel61 -> 61
        CodecProfileLevel.AVCLevel62 -> 62
        else -> 0
    }

    /** MediaCodec HEVC level flag (main or high tier) → ffprobe's level number (153 for 5.1). */
    fun hevcLevel(flag: Int): Int = when (flag) {
        CodecProfileLevel.HEVCMainTierLevel1, CodecProfileLevel.HEVCHighTierLevel1 -> 30
        CodecProfileLevel.HEVCMainTierLevel2, CodecProfileLevel.HEVCHighTierLevel2 -> 60
        CodecProfileLevel.HEVCMainTierLevel21, CodecProfileLevel.HEVCHighTierLevel21 -> 63
        CodecProfileLevel.HEVCMainTierLevel3, CodecProfileLevel.HEVCHighTierLevel3 -> 90
        CodecProfileLevel.HEVCMainTierLevel31, CodecProfileLevel.HEVCHighTierLevel31 -> 93
        CodecProfileLevel.HEVCMainTierLevel4, CodecProfileLevel.HEVCHighTierLevel4 -> 120
        CodecProfileLevel.HEVCMainTierLevel41, CodecProfileLevel.HEVCHighTierLevel41 -> 123
        CodecProfileLevel.HEVCMainTierLevel5, CodecProfileLevel.HEVCHighTierLevel5 -> 150
        CodecProfileLevel.HEVCMainTierLevel51, CodecProfileLevel.HEVCHighTierLevel51 -> 153
        CodecProfileLevel.HEVCMainTierLevel52, CodecProfileLevel.HEVCHighTierLevel52 -> 156
        CodecProfileLevel.HEVCMainTierLevel6, CodecProfileLevel.HEVCHighTierLevel6 -> 180
        CodecProfileLevel.HEVCMainTierLevel61, CodecProfileLevel.HEVCHighTierLevel61 -> 183
        CodecProfileLevel.HEVCMainTierLevel62, CodecProfileLevel.HEVCHighTierLevel62 -> 186
        else -> 0
    }
}
