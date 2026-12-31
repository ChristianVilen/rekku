import Foundation
import Observation
import RekkuProtocol
import UIKit
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "images")

/// An image in a compose box. It prepares and uploads itself, also while its chat is closed. After a
/// handover, two boxes can have the same one.
@MainActor
@Observable
final class DraftImage: Identifiable {
  enum State: Equatable {
    case preparing
    case uploading
    case ready(ChatImage)
    case failed(String)
  }

  private(set) var state: State
  /// The image for the screen. `nil` until it is prepared, and for an image that came back from a
  /// prompt.
  private(set) var preview: UIImage?

  /// `nil` when the image is prepared, because the closure can hold a full photo of the camera.
  @ObservationIgnored private var load: (@Sendable () async throws -> PickedImage)?
  @ObservationIgnored private let store: ImageStore?
  /// The file that `load` gave, until it is prepared. It stays after a failure, because a dropped or
  /// pasted image gives the same file at the next try.
  @ObservationIgnored private var copy: URL?
  @ObservationIgnored private var prepared: PreparedImage?
  @ObservationIgnored private var task: Task<Void, Never>?
  @ObservationIgnored private var reconnects = 0
  /// How many compose boxes have the image.
  @ObservationIgnored private var boxes = 1
  /// `false` when another try of the upload would give the same answer.
  @ObservationIgnored private var canRetryAlone = false

  init(store: ImageStore?, load: @escaping @Sendable () async throws -> PickedImage) {
    self.store = store
    self.load = load
    state = .preparing
    start()
  }

  /// An image of a prompt that was not sent.
  init(uploaded image: ChatImage) {
    store = nil
    state = .ready(image)
  }

  var uploaded: ChatImage? {
    if case .ready(let image) = state { image } else { nil }
  }

  var hasFailed: Bool {
    if case .failed = state { true } else { false }
  }

  func retry() {
    guard hasFailed else { return }
    start()
  }

  /// The old upload can hang on a dead connection, so it gets one more try after its failure.
  func connectionDidReturn() {
    reconnects += 1
    if hasFailed, canRetryAlone { start() }
  }

  /// A second box has the image too.
  func joinBox() {
    boxes += 1
  }

  /// Ends the work when no other box has the image.
  func leaveBox() {
    boxes -= 1
    guard boxes == 0 else { return }
    task?.cancel()
    removeCopy()
  }

  private func start() {
    guard let store else { return }
    canRetryAlone = false
    state = prepared == nil ? .preparing : .uploading
    task = Task {
      do {
        let prepared = try await prepare()
        try Task.checkCancellation()
        state = .uploading
        state = .ready(try await upload(prepared, to: store))
        self.prepared = nil
      } catch {
        guard !Task.isCancelled else { return }
        logger.error("An image failed: \(error.localizedDescription, privacy: .public)")
        state = .failed(error.localizedDescription)
      }
    }
  }

  private func prepare() async throws -> PreparedImage {
    if let prepared { return prepared }
    guard let load else { throw ImagePreparer.Failure.unreadable }
    let picked = try await load()
    if case .file(let url) = picked, url != copy {
      removeCopy()
      copy = url
    }
    if Task.isCancelled {
      removeCopy()
      throw CancellationError()
    }
    let result = try await ImagePreparer.shared.prepare(picked)
    removeCopy()
    prepared = result
    self.load = nil
    preview = result.preview
    return result
  }

  private func removeCopy() {
    if let copy { try? FileManager.default.removeItem(at: copy) }
    copy = nil
  }

  private func upload(_ prepared: PreparedImage, to store: ImageStore) async throws -> ChatImage {
    while true {
      let reconnectsAtStart = reconnects
      do {
        return try await store.upload(prepared)
      } catch {
        try Task.checkCancellation()
        canRetryAlone = !Self.isRefusal(error)
        guard canRetryAlone, reconnects != reconnectsAtStart else { throw error }
      }
    }
  }

  private static func isRefusal(_ error: any Error) -> Bool {
    if case ImageRequestFailure.refused(let error) = error { return error.code == .badMessage }
    return false
  }
}
