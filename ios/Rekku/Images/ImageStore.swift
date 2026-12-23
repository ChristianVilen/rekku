import RekkuProtocol
import SwiftUI

/// The images of the chats of one Mac. It uploads new ones, and gets the others from memory, from
/// the disk, or from the Mac.
@MainActor
final class ImageStore {
  private let files: ImageFileCache
  private let makeTransport: @MainActor () async throws -> any ImageTransport
  private let previews = NSCache<NSString, UIImage>()
  private var downloads: [ImageID: Task<Data, any Error>] = [:]

  /// For the full screen. An image from the phone has at most 1568 pixels, but one from the Mac can
  /// have more.
  private nonisolated static let maxPixels = 3000

  init(
    files: ImageFileCache, makeTransport: @escaping @MainActor () async throws -> any ImageTransport
  ) {
    self.files = files
    self.makeTransport = makeTransport
    previews.totalCostLimit = 64 * 1024 * 1024
  }

  /// Uploads an image. After that, this device has it already.
  func upload(_ prepared: PreparedImage) async throws -> ChatImage {
    let transport = try await makeTransport()
    let image = try await transport.upload(prepared.file, type: prepared.type)
    keep(prepared.preview, of: image.id)
    await files.store(prepared.file, as: image.id)
    return image
  }

  func cachedPreview(of image: ImageID) -> UIImage? {
    previews.object(forKey: image.rawValue as NSString)
  }

  /// The image at the size of a chat bubble.
  func preview(of image: ImageID) async throws -> UIImage {
    if let preview = cachedPreview(of: image) { return preview }
    let file = try await file(of: image)
    guard let preview = await Self.decode({ ImageDecoder.preview(of: file) }) else {
      throw ImagePreparer.Failure.unreadable
    }
    keep(preview, of: image)
    return preview
  }

  /// The image for the full screen.
  func fullImage(of image: ImageID) async throws -> UIImage {
    let file = try await file(of: image)
    let full = await Self.decode { ImageDecoder.image(of: file, maxPixels: Self.maxPixels) }
    guard let full else { throw ImagePreparer.Failure.unreadable }
    return full
  }

  private func keep(_ preview: UIImage, of image: ImageID) {
    let cost = preview.cgImage.map { $0.bytesPerRow * $0.height } ?? 0
    previews.setObject(preview, forKey: image.rawValue as NSString, cost: cost)
  }

  /// Two views of the same image share one download. It goes on when a view goes away.
  private func file(of image: ImageID) async throws -> Data {
    if let download = downloads[image] { return try await download.value }
    let download = Task {
      if let file = await files.file(of: image) { return file }
      let file = try await makeTransport().download(image)
      await files.store(file, as: image)
      return file
    }
    downloads[image] = download
    defer { downloads[image] = nil }
    return try await download.value
  }

  @concurrent
  private nonisolated static func decode(
    _ work: @Sendable () -> UIImage?
  ) async -> UIImage? {
    work()
  }
}

extension EnvironmentValues {
  /// The images of the paired Mac.
  @Entry var imageStore: ImageStore?
}
