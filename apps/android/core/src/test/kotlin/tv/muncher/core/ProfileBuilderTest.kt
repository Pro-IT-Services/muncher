package tv.muncher.core

import android.media.MediaCodecInfo.CodecProfileLevel as P
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import tv.muncher.core.playback.DecoderInfo
import tv.muncher.core.playback.DeviceCapabilities
import tv.muncher.core.playback.ProfileBuilder

class ProfileBuilderTest {
    private val fourK = listOf(
        DecoderInfo("video/avc", listOf(P.AVCProfileHigh), listOf(P.AVCLevel51), 3840, 2160),
        DecoderInfo("video/hevc", listOf(P.HEVCProfileMain, P.HEVCProfileMain10, P.HEVCProfileMain10HDR10), listOf(P.HEVCMainTierLevel51), 3840, 2160),
        DecoderInfo("video/dolby-vision", emptyList(), emptyList(), 3840, 2160),
        DecoderInfo("video/av01", listOf(P.AV1ProfileMain10), emptyList(), 3840, 2160),
        DecoderInfo("audio/mp4a-latm"),
        DecoderInfo("audio/ac3"),
        DecoderInfo("audio/eac3"),
        DecoderInfo("audio/opus"),
    )

    @Test fun fourKHdrTvWithAReceiver() {
        val p = ProfileBuilder.build("Test TV", DeviceCapabilities(
            decoders = fourK,
            screenHdr = setOf("HDR10", "HLG", "Dolby Vision"),
            passthrough = setOf("ac3", "eac3", "truehd"),
            passthroughChannels = 8,
            screenWidth = 3840, screenHeight = 2160,
        ))
        assertEquals(51, p.video["h264"]!!.maxLevel)
        assertEquals(153, p.video["hevc"]!!.maxLevel)
        assertEquals(listOf("Main", "Main 10"), p.video["hevc"]!!.profiles)
        assertEquals(listOf("HDR10", "HLG", "Dolby Vision"), p.video["hevc"]!!.hdr)
        assertEquals(10, p.video["av1"]!!.maxBitDepth)
        assertEquals(8, p.audio["truehd"]!!.maxChannels)
        assertFalse("no DTS decoder and no passthrough", "dts" in p.audio)
        assertEquals(listOf("h264", "hevc"), p.hlsVideo)
        assertEquals(listOf("aac", "ac3", "eac3"), p.hlsAudio)
    }

    @Test fun sdrScreenGetsNoHdr() {
        val p = ProfileBuilder.build("Stick", DeviceCapabilities(decoders = fourK, screenWidth = 1920, screenHeight = 1080))
        assertNull(p.video["hevc"]!!.hdr)
        // A 1080p screen still takes 4K files (the decoder scales them down).
        assertEquals(3840, p.video["hevc"]!!.maxWidth)
        assertTrue("ac3" in p.audio)
    }

    @Test fun levelFlagsMapToFfprobeNumbers() {
        assertEquals(52, ProfileBuilder.avcLevel(P.AVCLevel52))
        assertEquals(41, ProfileBuilder.avcLevel(P.AVCLevel41))
        assertEquals(156, ProfileBuilder.hevcLevel(P.HEVCHighTierLevel52))
        assertEquals(0, ProfileBuilder.hevcLevel(12345))
    }
}
