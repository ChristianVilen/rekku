#if DEBUG
  import CryptoKit
  import Foundation
  import RekkuProtocol
  import UIKit
  import os

  private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "demo")

  /// The image store of a `DemoMac`: drawings that it had from the start, and the uploads.
  @MainActor
  final class DemoImages {
    static let tall = image(1, width: 1176, height: 1568)
    static let wide = image(2, width: 1568, height: 880)
    static let thin = image(3, width: 1568, height: 60)
    /// The Mac does not have its file.
    static let lost = image(4, width: 1200, height: 900)
    /// Its first download fails.
    static let unsteady = image(5, width: 900, height: 900)
    /// An inline image attached to a tool call (without `type` or `bytes`, like tool results).
    static let toolPreview = ChatImage(
      image: ImageID(rawValue: String(repeating: "0", count: 63) + "6"),
      width: 1200, height: 720)

    private var uploads: [ImageID: Data] = [:]
    private var failed: Set<ImageID> = []

    /// An error that `URLSession` makes has this text. One made in code does not.
    private static let connectionLost = URLError(
      .networkConnectionLost,
      userInfo: [NSLocalizedDescriptionKey: "The network connection was lost."])

    private static func image(_ number: Int, width: Int, height: Int) -> ChatImage {
      ChatImage(
        image: ImageID(rawValue: String(repeating: "0", count: 63) + "\(number)"), type: .png,
        width: width, height: height, bytes: 90_000)
    }

    func store(_ file: Data, type: ImageType, failsFirst: Bool) throws -> ChatImage {
      let hash = SHA256.hash(data: file).map { String(format: "%02x", $0) }.joined()
      let id = ImageID(rawValue: hash)
      if failsFirst, failed.insert(id).inserted { throw Self.connectionLost }
      guard let image = UIImage(data: file)?.cgImage else {
        throw ImageRequestFailure.refused(
          ImageError(code: .badMessage, message: "The file is not an image."))
      }
      uploads[id] = file
      let stored = ChatImage(
        image: id, type: type, width: image.width, height: image.height, bytes: file.count)
      logger.notice("Stored \(String(describing: stored), privacy: .public)")
      return stored
    }

    func file(of image: ImageID) throws -> Data {
      if let file = uploads[image] { return file }
      if image == Self.unsteady.id, failed.insert(image).inserted {
        throw Self.connectionLost
      }
      let drawings = [Self.tall, Self.wide, Self.thin, Self.unsteady, Self.toolPreview]
      guard let known = drawings.first(where: { $0.id == image }) else {
        throw ImageRequestFailure.refused(
          ImageError(code: .unknownImage, message: "The Mac does not have this image any more."))
      }
      return Self.draw(known)
    }

    /// Circles on a background, with the size of the image as text.
    private static func draw(_ image: ChatImage) -> Data {
      let size = CGSize(width: image.width, height: image.height)
      let format = UIGraphicsImageRendererFormat()
      format.scale = 1
      return UIGraphicsImageRenderer(size: size, format: format).pngData { context in
        UIColor(Theme.snoozeAction).setFill()
        context.fill(CGRect(origin: .zero, size: size))
        let colors = [Theme.accent, Theme.working, Theme.waiting, Theme.claude, Theme.failure]
        let step = max(size.width, size.height) / 5
        for (index, color) in colors.enumerated() {
          UIColor(color).setFill()
          let place = CGFloat(index) / 5
          context.cgContext.fillEllipse(
            in: CGRect(x: place * size.width, y: place * size.height, width: step, height: step))
        }
        "\(image.width) × \(image.height)".draw(
          at: CGPoint(x: 24, y: 8),
          withAttributes: [
            .font: UIFont.boldSystemFont(ofSize: min(size.height * 0.6, 90)),
            .foregroundColor: UIColor(Theme.onAccent),
          ])
      }
    }
  }

  struct DemoImageTransport: ImageTransport {
    let mac: DemoMac

    func upload(_ file: Data, type: ImageType) async throws -> ChatImage {
      try await Task.sleep(for: mac.options.uploadTime)
      return try await mac.images.store(file, type: type, failsFirst: mac.options.failsUploads)
    }

    func download(_ image: ImageID) async throws -> Data {
      try await Task.sleep(for: .milliseconds(600))
      return try await mac.images.file(of: image)
    }
  }
#endif
