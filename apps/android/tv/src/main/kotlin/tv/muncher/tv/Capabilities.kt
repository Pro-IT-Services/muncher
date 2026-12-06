package tv.muncher.tv

import android.content.Context
import android.hardware.display.DisplayManager
import android.media.MediaCodecList
import android.os.Build
import android.view.Display
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.audio.AudioCapabilities
import tv.muncher.core.api.DeviceProfile
import tv.muncher.core.playback.DecoderInfo
import tv.muncher.core.playback.DeviceCapabilities
import tv.muncher.core.playback.ProfileBuilder

/** What this TV can play, read from Android, as the profile the server decides with. */
object Capabilities {

    @Volatile
    private var cached: DeviceProfile? = null

    fun profile(context: Context): DeviceProfile =
        cached ?: ProfileBuilder.build("Muncher for Android TV", read(context)).also { cached = it }

    /** Forget the profile, for example when the TV is plugged into another receiver. */
    fun refresh() { cached = null }

    @OptIn(UnstableApi::class)
    private fun read(context: Context): DeviceCapabilities {
        val decoders = MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos
            .filter { !it.isEncoder }
            .flatMap { info ->
                info.supportedTypes.map { type ->
                    val caps = runCatching { info.getCapabilitiesForType(type) }.getOrNull()
                    DecoderInfo(
                        mime = type.lowercase(),
                        profiles = caps?.profileLevels?.map { it.profile }.orEmpty(),
                        levels = caps?.profileLevels?.map { it.level }.orEmpty(),
                        maxWidth = caps?.videoCapabilities?.supportedWidths?.upper ?: 0,
                        maxHeight = caps?.videoCapabilities?.supportedHeights?.upper ?: 0,
                    )
                }
            }

        val display = context.getSystemService(DisplayManager::class.java)?.getDisplay(Display.DEFAULT_DISPLAY)
        val hdrTypes: IntArray = when {
            display == null -> IntArray(0)
            Build.VERSION.SDK_INT >= 34 -> display.mode.supportedHdrTypes
            else -> @Suppress("DEPRECATION") (display.hdrCapabilities?.supportedHdrTypes ?: IntArray(0))
        }
        val screenHdr = hdrTypes.toList().mapNotNull {
            when (it) {
                Display.HdrCapabilities.HDR_TYPE_DOLBY_VISION -> "Dolby Vision"
                Display.HdrCapabilities.HDR_TYPE_HDR10 -> "HDR10"
                Display.HdrCapabilities.HDR_TYPE_HLG -> "HLG"
                Display.HdrCapabilities.HDR_TYPE_HDR10_PLUS -> "HDR10+"
                else -> null
            }
        }.toSet()
        // The largest mode the screen offers, not the one in use: the TV switches to it.
        val mode = display?.supportedModes?.maxByOrNull { it.physicalWidth * it.physicalHeight }

        val audio = AudioCapabilities.getCapabilities(context, AudioAttributes.DEFAULT, null)
        val passthrough = buildSet {
            if (audio.supportsEncoding(C.ENCODING_AC3)) add("ac3")
            if (audio.supportsEncoding(C.ENCODING_E_AC3) || audio.supportsEncoding(C.ENCODING_E_AC3_JOC)) add("eac3")
            if (audio.supportsEncoding(C.ENCODING_DOLBY_TRUEHD)) add("truehd")
            if (audio.supportsEncoding(C.ENCODING_DTS) || audio.supportsEncoding(C.ENCODING_DTS_HD)) add("dts")
        }

        return DeviceCapabilities(
            decoders = decoders,
            screenHdr = screenHdr,
            passthrough = passthrough,
            passthroughChannels = audio.maxChannelCount,
            screenWidth = mode?.physicalWidth ?: 0,
            screenHeight = mode?.physicalHeight ?: 0,
        )
    }
}
