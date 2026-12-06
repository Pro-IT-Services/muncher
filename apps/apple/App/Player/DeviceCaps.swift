import AVFoundation
import UIKit
import VideoToolbox
import MuncherKit

/// What this device decodes and its screen shows, as the profile the server plays to.
enum DeviceCaps {
    static func profile() -> DeviceProfile {
        AppleProfile.build(name: AppModel.device.client, caps: current())
    }

    static func current() -> AppleCapabilities {
        var hdr = Set<String>()
        #if os(tvOS)
        // What the TV behind the Apple TV shows.
        let modes = AVPlayer.availableHDRModes
        if modes.contains(.hdr10) { hdr.insert("HDR10") }
        if modes.contains(.hlg) { hdr.insert("HLG") }
        if modes.contains(.dolbyVision) { hdr.insert("Dolby Vision") }
        #else
        // iPhones and iPads with an HDR screen show all three.
        if AVPlayer.eligibleForHDRPlayback { hdr = ["HDR10", "HLG", "Dolby Vision"] }
        #endif
        let screen = UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.screen }.first
        let px = screen?.nativeBounds.size ?? .zero
        return AppleCapabilities(
            hevc: VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC),
            av1: VTIsHardwareDecodeSupported(kCMVideoCodecType_AV1),
            screenHdr: hdr,
            screenWidth: Int(max(px.width, px.height)),
            screenHeight: Int(min(px.width, px.height))
        )
    }
}
