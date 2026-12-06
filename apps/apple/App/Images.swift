import SwiftUI
import ImageIO
import MuncherKit

/// Loads artwork with the sign-in (images need it, so AsyncImage can't), scaled down to the size
/// shown and kept in memory.
final class ImageLoader: Sendable {
    private let client: MuncherClient
    private let cache = Cache()

    init(client: MuncherClient) { self.client = client }

    /// The image at `url`, decoded at most `maxPixels` wide or tall.
    nonisolated func image(_ url: URL, maxPixels: Int) async -> UIImage? {
        let key = "\(url.absoluteString)#\(maxPixels)" as NSString
        if let hit = cache.object(forKey: key) { return hit }
        guard let data = try? await client.data(url) else { return nil }
        guard let image = Self.decode(data, maxPixels: maxPixels) else { return nil }
        cache.setObject(image, forKey: key, cost: image.cost)
        return image
    }

    private nonisolated static func decode(_ data: Data, maxPixels: Int) -> UIImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixels,
        ]
        guard let cg = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        return UIImage(cgImage: cg)
    }

    private nonisolated final class Cache: NSCache<NSString, UIImage>, @unchecked Sendable {
        override init() {
            super.init()
            totalCostLimit = 200 << 20
        }
    }
}

private extension UIImage {
    nonisolated var cost: Int { Int(size.width * size.height * scale * scale * 4) }
}

/// An artwork image by id: a quiet placeholder until it loads, or when there is none.
struct Artwork: View {
    @Environment(AppModel.self) private var app
    var id: String?
    /// The longest side as shown, in points.
    var size: CGFloat
    var contentMode: ContentMode = .fill
    /// Where a fitted image sits in its frame.
    var alignment: Alignment = .center
    /// Told whether the image loaded (false when there is none or it failed).
    var onLoad: ((Bool) -> Void)? = nil
    @State private var image: UIImage?
    @Environment(\.displayScale) private var scale

    var body: some View {
        // The frame around it decides the size; the image only fills (or fits) it.
        Rectangle()
            .fill(image == nil && contentMode == .fill ? Theme.raised : .clear)
            .overlay(alignment: alignment) {
                if let image {
                    Image(uiImage: image).resizable().aspectRatio(contentMode: contentMode)
                }
            }
            .clipped()
        .task(id: id) {
            image = nil
            guard let s = app.session, let url = s.client.imageURL(id) else { onLoad?(false); return }
            image = await s.images.image(url, maxPixels: Int(size * scale))
            if !Task.isCancelled { onLoad?(image != nil) }
        }
    }
}
