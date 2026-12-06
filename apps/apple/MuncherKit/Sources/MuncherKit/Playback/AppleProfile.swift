import Foundation

/// What this iPhone, iPad or Apple TV and its screen can do. The app collects it
/// (VideoToolbox's `VTIsHardwareDecodeSupported`, `AVPlayer.availableHDRModes`, the screen); turning it into Muncher's `DeviceProfile` is here so it can be tested.
public struct AppleCapabilities: Sendable, Equatable {
    /// HEVC decodes in hardware (every Apple TV 4K, iPhones since the 7).
    public var hevc: Bool
    /// AV1 decodes in hardware (A17 Pro, M3 and later).
    public var av1: Bool
    /// HDR10, HLG, Dolby Vision: what the screen (or the TV behind the Apple TV) shows.
    public var screenHdr: Set<String>
    /// The screen's size in pixels; 0 for no limit.
    public var screenWidth: Int
    public var screenHeight: Int

    public init(hevc: Bool = true, av1: Bool = false, screenHdr: Set<String> = [], screenWidth: Int = 0, screenHeight: Int = 0) {
        self.hevc = hevc; self.av1 = av1; self.screenHdr = screenHdr
        self.screenWidth = screenWidth; self.screenHeight = screenHeight
    }
}

/// AVPlayer plays mp4 and mov files as they are and the server's fMP4 HLS for everything else;
/// the codec list follows the server's safari.yaml, trimmed to what this device decodes.
public enum AppleProfile {
    public static func build(name: String, caps: AppleCapabilities) -> DeviceProfile {
        // Larger than the screen still plays (it is scaled down), but never more than 4K.
        func limit(_ screen: Int, _ fourK: Int) -> Int { screen > 0 ? max(screen, fourK) : fourK }
        let maxW = limit(caps.screenWidth, 3840), maxH = limit(caps.screenHeight, 2160)
        let tenBitHdr = ["HDR10", "HLG", "Dolby Vision"].filter(caps.screenHdr.contains)

        var video: [String: VideoCaps] = [
            "h264": VideoCaps(profiles: ["Constrained Baseline", "Baseline", "Main", "High"], maxLevel: 52, maxWidth: maxW, maxHeight: maxH),
        ]
        if caps.hevc {
            video["hevc"] = VideoCaps(profiles: ["Main", "Main 10"], maxLevel: 153, maxBitDepth: 10,
                                      hdr: tenBitHdr.isEmpty ? nil : tenBitHdr, maxWidth: maxW, maxHeight: maxH)
        }
        if caps.av1 {
            let av1Hdr = tenBitHdr.filter { $0 != "Dolby Vision" }
            video["av1"] = VideoCaps(profiles: ["Main"], maxBitDepth: 10, hdr: av1Hdr.isEmpty ? nil : av1Hdr, maxWidth: maxW, maxHeight: maxH)
        }

        // AVPlayer decodes all of these itself and mixes down to what the speakers have.
        let audio: [String: AudioCaps] = [
            "aac": AudioCaps(maxChannels: 6),
            "mp3": AudioCaps(),
            "ac3": AudioCaps(maxChannels: 6),
            "eac3": AudioCaps(maxChannels: 8),
            "flac": AudioCaps(maxChannels: 8),
            "alac": AudioCaps(maxChannels: 8),
        ]

        var profile = DeviceProfile(
            name: name,
            containers: ["mp4", "mov"],
            video: video,
            audio: audio,
            hlsVideo: ["h264", "hevc", "av1"].filter { video[$0] != nil },
            hlsAudio: ["aac", "ac3", "eac3", "flac"]
        )
        profile.audioTrackSwitch = true
        profile.textSubtitles = true
        profile.imageSubtitles = false
        return profile
    }
}
