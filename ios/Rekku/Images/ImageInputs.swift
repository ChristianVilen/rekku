import AVFoundation
import ImageIO
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

/// Why an image did not come into the compose box.
enum ImageNotice: Equatable {
  case cameraDenied
  case tooMany

  var message: String {
    switch self {
    case .cameraDenied:
      String(localized: "Camera access is off. Turn it on in Settings to take photos.")
    case .tooMany:
      String(
        localized: """
          A prompt takes at most \(ChatDraft.maxImages) images and \(ChatDraft.maxAttachments) \
          attachments in all.
          """)
    }
  }
}

struct ImageNoticeOverlay: View {
  @Binding var notice: ImageNotice?

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      if let notice {
        ComposeErrorBanner(
          message: notice.message,
          symbolName: notice == .cameraDenied ? "video.slash" : "exclamationmark.triangle.fill",
          showsSettings: notice == .cameraDenied, dismissLabel: "Dismiss",
          onDismiss: { self.notice = nil }
        )
        .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .animation(.spring(duration: 0.22, bounce: 0), value: notice)
  }
}

/// The ways to add an image that open a screen.
enum ImageSourceScreen {
  case library
  case camera
}

typealias ImageLoad = @Sendable () async throws -> PickedImage

/// The button for images in the compose box.
struct ImageMenu: View {
  let onOpen: (ImageSourceScreen) -> Void
  let onPaste: ([ImageLoad]) -> Void

  @Environment(\.scenePhase) private var scenePhase
  @State private var canPaste = false

  var body: some View {
    Menu {
      Button("Photo library", systemImage: "photo.on.rectangle") { onOpen(.library) }
      if UIImagePickerController.isSourceTypeAvailable(.camera) {
        Button("Take a photo", systemImage: "camera") { onOpen(.camera) }
      }
      if canPaste {
        // The system lets only its own button read the clipboard without a question.
        PasteButton(supportedContentTypes: [.image]) { items in
          onPaste(items.compactMap { $0.startLoadingImage() })
        }
      }
    } label: {
      Label("Add images", systemImage: "photo.badge.plus")
    }
    .menuStyle(.button)
    .buttonStyle(ComposeButtonStyle())
    .onAppear(perform: checkPasteboard)
    .onChange(of: scenePhase) { checkPasteboard() }
    .onReceive(
      NotificationCenter.default.publisher(for: UIPasteboard.changedNotification)
        .receive(on: RunLoop.main)
    ) { _ in checkPasteboard() }
  }

  /// This does not read the content, so the system does not ask the owner.
  private func checkPasteboard() {
    canPaste = UIPasteboard.general.hasImages
  }
}

extension NSItemProvider {
  /// Starts at once, because the owner can copy something else before the image has its turn. `nil`
  /// when the item is not an image.
  fileprivate func startLoadingImage() -> ImageLoad? {
    // UIKit's own archive of a `UIImage` can be on the clipboard as an image too, but ImageIO cannot
    // read it. So this picks the type, which `loadTransferable` does not allow.
    let readable = CGImageSourceCopyTypeIdentifiers() as? [String] ?? []
    guard
      let type = registeredContentTypes(conformingTo: .image)
        .first(where: { readable.contains($0.identifier) })
    else { return nil }
    let (images, continuation) = AsyncThrowingStream.makeStream(of: PickedImage.self)
    _ = loadFileRepresentation(for: type) { url, _, _ in
      continuation.yield(
        with: Result {
          guard let url else { throw ImagePreparer.Failure.unreadable }
          return try PickedImage(copying: url)
        })
      continuation.finish()
    }
    let load = Task {
      for try await image in images { return image }
      throw ImagePreparer.Failure.unreadable
    }
    return { try await load.value }
  }
}

/// The photo library, the camera, and a drop on the compose box.
struct ImageInputs: ViewModifier {
  @Binding var screen: ImageSourceScreen?
  @Binding var notice: ImageNotice?
  let freePlaces: Int
  let canDrop: Bool
  let onAdd: ([ImageLoad]) -> Void

  @State private var showsLibrary = false
  @State private var showsCamera = false
  @State private var photos: [PhotosPickerItem] = []

  func body(content: Content) -> some View {
    content
      .photosPicker(
        isPresented: $showsLibrary, selection: $photos, maxSelectionCount: max(freePlaces, 1),
        selectionBehavior: .ordered, matching: .images,
        // Without this, the system can first make a JPEG from the original.
        preferredItemEncoding: .current
      )
      .fullScreenCover(isPresented: $showsCamera) {
        CameraPicker { photo in onAdd([{ .photo(photo) }]) }
          .ignoresSafeArea()
      }
      .dropDestination(for: PickedImage.self, isEnabled: canDrop) { images, _ in
        onAdd(images.map { image in { image } })
      }
      .onChange(of: screen) { _, opened in
        guard let opened else { return }
        screen = nil
        open(opened)
      }
      .onChange(of: photos) { _, chosen in
        guard !chosen.isEmpty else { return }
        photos = []
        onAdd(chosen.map { photo in { try await photo.loadPickedImage() } })
      }
  }

  private func open(_ screen: ImageSourceScreen) {
    guard freePlaces > 0 else {
      notice = .tooMany
      return
    }
    notice = nil
    switch screen {
    case .library:
      showsLibrary = true
    case .camera:
      Task {
        if await AVCaptureDevice.requestAccess(for: .video) {
          showsCamera = true
        } else {
          notice = .cameraDenied
        }
      }
    }
  }
}

extension PhotosPickerItem {
  fileprivate func loadPickedImage() async throws -> PickedImage {
    guard let image = try await loadTransferable(type: PickedImage.self) else {
      throw ImagePreparer.Failure.unreadable
    }
    return image
  }
}

private struct CameraPicker: UIViewControllerRepresentable {
  let onTake: (UIImage) -> Void

  @Environment(\.dismiss) private var dismiss

  func makeUIViewController(context: Context) -> UIImagePickerController {
    let picker = UIImagePickerController()
    picker.sourceType = .camera
    picker.delegate = context.coordinator
    return picker
  }

  func updateUIViewController(_ picker: UIImagePickerController, context: Context) {}

  func makeCoordinator() -> Coordinator {
    Coordinator(onTake: onTake, dismiss: dismiss)
  }

  final class Coordinator: NSObject, UIImagePickerControllerDelegate,
    UINavigationControllerDelegate
  {
    private let onTake: (UIImage) -> Void
    private let dismiss: DismissAction

    init(onTake: @escaping (UIImage) -> Void, dismiss: DismissAction) {
      self.onTake = onTake
      self.dismiss = dismiss
    }

    func imagePickerController(
      _ picker: UIImagePickerController,
      didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]
    ) {
      if let photo = info[.originalImage] as? UIImage { onTake(photo) }
      dismiss()
    }

    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
      dismiss()
    }
  }
}
