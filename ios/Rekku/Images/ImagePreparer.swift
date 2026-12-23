import CoreGraphics
import CoreTransferable
import Foundation
import ImageIO
import RekkuProtocol
import UIKit
import UniformTypeIdentifiers

/// An image that the owner chose, as it came.
enum PickedImage: Transferable {
  /// A copy that belongs to the app.
  case file(URL)
  case photo(UIImage)

  static var transferRepresentation: some TransferRepresentation {
    FileRepresentation(importedContentType: .image) { received in
      try PickedImage(copying: received.file)
    }
  }

  /// For a file of the system, which goes away when the closure that got it ends.
  init(copying file: URL) throws {
    let copy = URL.temporaryDirectory
      .appending(path: UUID().uuidString, directoryHint: .notDirectory)
      .appendingPathExtension(file.pathExtension)
    try FileManager.default.copyItem(at: file, to: copy)
    self = .file(copy)
  }
}

/// An image that can go to the server.
struct PreparedImage: Sendable {
  let file: Data
  let type: ImageType
  /// The image for the screen.
  let preview: UIImage
}

/// Makes a chosen image fit the limits of Chasm. It works on one image at a time, so that ten large
/// photos do not need their memory together.
actor ImagePreparer {
  enum Failure: LocalizedError {
    case unreadable
    case tooLarge

    var errorDescription: String? {
      switch self {
      case .unreadable: String(localized: "This image cannot be read.")
      case .tooLarge: String(localized: "This image is too large.")
      }
    }
  }

  static let shared = ImagePreparer()

  private static let maxPixels = 1568
  /// Chasm limits the sum of a prompt, and with this limit ten images always fit.
  private static let maxBytes = 1_200_000

  func prepare(_ picked: PickedImage) throws -> PreparedImage {
    // The bitmaps of ImageIO can stay until the pool drains.
    try autoreleasepool {
      let source = try Self.source(of: picked)
      guard let image = ImageDecoder.decode(source, maxPixels: Self.maxPixels) else {
        throw Failure.unreadable
      }
      let isPNG = CGImageSourceGetType(source) as String? == UTType.png.identifier
      let (file, type) = try Self.encode(image, prefersPNG: isPNG)
      guard let preview = ImageDecoder.preview(of: file) else { throw Failure.unreadable }
      return PreparedImage(file: file, type: type, preview: preview)
    }
  }

  private static func source(of picked: PickedImage) throws -> CGImageSource {
    let source: CGImageSource? =
      switch picked {
      case .file(let url):
        CGImageSourceCreateWithURL(url as CFURL, ImageDecoder.sourceOptions)
      case .photo(let photo):
        photo.jpegData(compressionQuality: 0.95).flatMap {
          CGImageSourceCreateWithData($0 as CFData, ImageDecoder.sourceOptions)
        }
      }
    guard let source else { throw Failure.unreadable }
    return source
  }

  private static func encode(
    _ image: CGImage, prefersPNG: Bool
  ) throws -> (file: Data, type: ImageType) {
    if prefersPNG || hasTransparency(image) {
      let bitmap = try redraw(image, isOpaque: false)
      if let file = write(bitmap, as: .png), file.count <= maxBytes { return (file, .png) }
    }
    let bitmap = try redraw(image, isOpaque: true)
    for quality in [0.85, 0.75, 0.6, 0.45, 0.3, 0.15] {
      if let file = write(bitmap, as: .jpeg, quality: quality), file.count <= maxBytes {
        return (file, .jpeg)
      }
    }
    throw Failure.tooLarge
  }

  /// Draws the image into a new bitmap with 8 bits and normal colours. Only pixels go over, so
  /// nothing of the metadata does. An opaque bitmap gets a white background.
  private static func redraw(_ image: CGImage, isOpaque: Bool) throws -> CGImage {
    let alpha = isOpaque ? CGImageAlphaInfo.noneSkipLast : .premultipliedLast
    guard let colors = CGColorSpace(name: CGColorSpace.sRGB),
      let context = CGContext(
        data: nil, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: 0,
        space: colors, bitmapInfo: alpha.rawValue)
    else { throw Failure.unreadable }
    let frame = CGRect(x: 0, y: 0, width: image.width, height: image.height)
    if isOpaque {
      context.setFillColor(red: 1, green: 1, blue: 1, alpha: 1)
      context.fill(frame)
    }
    context.draw(image, in: frame)
    guard let bitmap = context.makeImage() else { throw Failure.unreadable }
    return bitmap
  }

  /// `true` when at least one pixel is not opaque. Many opaque images have an alpha channel too.
  private static func hasTransparency(_ image: CGImage) -> Bool {
    switch image.alphaInfo {
    case .none, .noneSkipFirst, .noneSkipLast: return false
    default: break
    }
    guard
      let context = CGContext(
        data: nil, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: 0,
        space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.alphaOnly.rawValue)
    else { return true }
    context.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
    guard let data = context.data else { return true }
    let bytes = UnsafeRawBufferPointer(start: data, count: context.bytesPerRow * context.height)
    return (0..<context.height).contains { row in
      bytes[(row * context.bytesPerRow)...].prefix(context.width).contains { $0 < 255 }
    }
  }

  private static func write(_ image: CGImage, as type: UTType, quality: Double? = nil) -> Data? {
    let data = NSMutableData()
    guard
      let destination = CGImageDestinationCreateWithData(
        data, type.identifier as CFString, 1, nil)
    else { return nil }
    let options = quality.map { [kCGImageDestinationLossyCompressionQuality: $0] as CFDictionary }
    CGImageDestinationAddImage(destination, image, options)
    guard CGImageDestinationFinalize(destination) else { return nil }
    return data as Data
  }
}

/// Reads images at the size that the app needs, so that a large photo never needs the memory of its
/// full bitmap.
enum ImageDecoder {
  /// Enough for the largest image in a chat bubble at 3 pixels per point.
  private static let previewPixels = 780

  static var sourceOptions: CFDictionary {
    [kCGImageSourceShouldCache: false] as CFDictionary
  }

  static func preview(of file: Data) -> UIImage? {
    image(of: file, maxPixels: previewPixels)
  }

  static func image(of file: Data, maxPixels: Int) -> UIImage? {
    CGImageSourceCreateWithData(file as CFData, sourceOptions)
      .flatMap { decode($0, maxPixels: maxPixels) }
      .map { UIImage(cgImage: $0) }
  }

  /// Applies the orientation. Does not make a small image larger.
  static func decode(_ source: CGImageSource, maxPixels: Int) -> CGImage? {
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true,
      kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceShouldCacheImmediately: true,
      kCGImageSourceThumbnailMaxPixelSize: maxPixels,
    ]
    return CGImageSourceCreateThumbnailAtIndex(
      source, CGImageSourceGetPrimaryImageIndex(source), options as CFDictionary)
  }
}
