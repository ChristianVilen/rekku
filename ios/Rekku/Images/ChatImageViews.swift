import RekkuProtocol
import SwiftUI

/// The images in the bubble of a prompt.
struct PromptImages: View {
  let images: [ChatImage]
  let onOpen: (ChatImage) -> Void

  var body: some View {
    if images.count == 1 {
      SingleImage(image: images[0]) { onOpen(images[0]) }
    } else if !images.isEmpty {
      ViewThatFits(in: .horizontal) {
        ImageGrid(images: images, columns: 3, onOpen: onOpen)
        ImageGrid(images: images, columns: 2, onOpen: onOpen)
      }
    }
  }
}

/// The images of a prompt on a small card.
struct ImageThumbnailRow: View {
  let images: [ChatImage]
  let onOpen: (ChatImage) -> Void

  var body: some View {
    if !images.isEmpty {
      ScrollView(.horizontal) {
        HStack(spacing: 6) {
          // The same image can be there two times, and the images of a prompt never change.
          ForEach(images.indices, id: \.self) { index in
            ChatImageButton(
              image: images[index], number: index + 1, count: images.count, isSmall: true,
              onOpen: { onOpen(images[index]) }
            )
            .frame(width: 48, height: 48)
          }
        }
      }
      .scrollIndicators(.hidden)
      .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
      .padding(.vertical, 4)
    }
  }
}

/// One image in its own shape, which it has before it is loaded.
private struct SingleImage: View {
  let image: ChatImage
  let onOpen: () -> Void

  var body: some View {
    let size = Self.size(of: image)
    ChatImageButton(image: image, number: 1, count: 1, isSmall: false, onOpen: onOpen)
      .aspectRatio(size, contentMode: .fit)
      .frame(maxWidth: size.width, maxHeight: size.height)
  }

  /// A very long and thin image gets a crop that a finger can hit.
  private static func size(of image: ChatImage) -> CGSize {
    let width = CGFloat(max(image.width, 1))
    let height = CGFloat(max(image.height, 1))
    let scale = min(240 / width, 260 / height, 1)
    return CGSize(width: max(width * scale, 64), height: max(height * scale, 64))
  }
}

private struct ImageGrid: View {
  let images: [ChatImage]
  let columns: Int
  let onOpen: (ChatImage) -> Void

  var body: some View {
    Grid(horizontalSpacing: 6, verticalSpacing: 6) {
      ForEach(Array(stride(from: 0, to: images.count, by: columns)), id: \.self) { start in
        GridRow {
          ForEach(start..<min(start + columns, images.count), id: \.self) { index in
            ChatImageButton(
              image: images[index], number: index + 1, count: images.count, isSmall: true,
              onOpen: { onOpen(images[index]) }
            )
            .frame(width: 84, height: 84)
          }
        }
      }
    }
  }
}

/// An image that loads itself when it comes near the screen, and lets go of its bitmap when it is far
/// away. The transcript is not a lazy stack, so all its images exist at the same time. The image fills
/// the space that it gets. A tap opens it, or loads it again after a failure.
private struct ChatImageButton: View {
  let image: ChatImage
  let number: Int
  let count: Int
  /// `true` when there is no space for words.
  let isSmall: Bool
  let onOpen: () -> Void

  private enum Phase: Equatable {
    case loading
    case loaded(UIImage)
    /// The Mac does not have it any more.
    case missing
    case failed
  }

  private struct Load: Equatable {
    let image: ImageID
    let attempt: Int
    let isNear: Bool?
  }

  @Environment(\.imageStore) private var store
  @State private var phase = Phase.loading
  @State private var attempt = 0
  /// `true` on the screen and up to one screen above and below it. `nil` until the first layout.
  @State private var isNear: Bool?

  var body: some View {
    let phase = shownPhase
    Button {
      switch phase {
      case .loaded: onOpen()
      case .failed: attempt += 1
      case .loading, .missing: break
      }
    } label: {
      Theme.well
        .overlay {
          switch phase {
          case .loading:
            if isNear == true { ProgressView() }
          case .loaded(let preview):
            Image(uiImage: preview)
              .resizable()
              .scaledToFill()
          case .missing:
            ImageNote(text: "Not on the Mac any more", symbolName: "photo", isSmall: isSmall)
          case .failed:
            ImageNote(text: "Try again", symbolName: "arrow.clockwise", isSmall: isSmall)
          }
        }
        .clipShape(.rect(cornerRadius: 8))
        // The part of the image that the clip hides must not take taps.
        .contentShape(.rect)
    }
    .buttonStyle(.plain)
    // Not `disabled`, which makes the words too dark to read.
    .allowsHitTesting(phase != .missing)
    .accessibilityLabel(count == 1 ? "Image" : "Image \(number) of \(count)")
    .accessibilityValue(Self.value(of: phase))
    .accessibilityHint(Self.hint(of: phase))
    .accessibilityAddTraits(.isImage)
    .accessibilityRemoveTraits(phase == .missing ? .isButton : [])
    .onGeometryChange(for: Bool.self, of: Self.isNearScreen) { isNear = $0 }
    .task(id: Load(image: image.id, attempt: attempt, isNear: isNear)) { await load() }
  }

  /// `true` also when no scroll view is around the image.
  private nonisolated static func isNearScreen(_ geometry: GeometryProxy) -> Bool {
    guard let screen = geometry.bounds(of: .scrollView(axis: .vertical)) else { return true }
    let height = screen.height
    let frame = geometry.frame(in: .scrollView(axis: .vertical))
    return frame.maxY > -height && frame.minY < 2 * height
  }

  /// An image from memory shows in the first frame.
  private var shownPhase: Phase {
    if phase == .loading, isNear != false, let preview = store?.cachedPreview(of: image.id) {
      return .loaded(preview)
    }
    return phase
  }

  private func load() async {
    guard let store, let isNear else { return }
    guard isNear else {
      if case .loaded = phase { phase = .loading }
      return
    }
    switch phase {
    case .loaded, .missing: return
    case .loading, .failed: phase = .loading
    }
    do {
      let preview = try await store.preview(of: image.id)
      // Else an image that is far away again would keep its bitmap.
      guard !Task.isCancelled else { return }
      phase = .loaded(preview)
    } catch {
      guard !Task.isCancelled else { return }
      phase = error.isUnknownImage ? .missing : .failed
    }
  }

  private static func hint(of phase: Phase) -> LocalizedStringKey {
    switch phase {
    case .loaded: "Opens the image"
    case .failed: "Loads the image again"
    case .loading, .missing: ""
    }
  }

  private static func value(of phase: Phase) -> LocalizedStringKey {
    switch phase {
    case .loading: "Loading"
    case .loaded: ""
    case .missing: "Not on the Mac any more"
    case .failed: "Could not load"
    }
  }
}

private struct ImageNote: View {
  let text: LocalizedStringKey
  let symbolName: String
  let isSmall: Bool

  var body: some View {
    VStack(spacing: 6) {
      Image(systemName: symbolName)
      if !isSmall {
        Text(text)
          .font(.footnote)
          .multilineTextAlignment(.center)
          .minimumScaleFactor(0.6)
      }
    }
    .foregroundStyle(Theme.muted)
    .padding(4)
  }
}

extension Error {
  fileprivate var isUnknownImage: Bool {
    guard case .refused(let refusal)? = self as? ImageRequestFailure else { return false }
    return refusal.code == .unknownImage
  }
}

/// One image on the whole screen, with zoom.
struct ImageViewer: View {
  let image: ChatImage

  @Environment(\.imageStore) private var store
  @Environment(\.dismiss) private var dismiss
  @State private var full: UIImage?
  @State private var problem: String?
  @State private var attempt = 0

  var body: some View {
    let preview = store?.cachedPreview(of: image.id)
    NavigationStack {
      ZStack {
        // The small image shows until the full one is here.
        if let shown = full ?? preview {
          ZoomableImage(image: shown)
            .ignoresSafeArea()
            .accessibilityElement()
            .accessibilityLabel("Image")
            .accessibilityAddTraits(.isImage)
        } else if let problem {
          ContentUnavailableView {
            Label("Cannot show the image", systemImage: "photo")
          } description: {
            Text(problem)
          } actions: {
            Button("Try again") { attempt += 1 }
              .buttonStyle(CardButtonStyle(look: .prominent))
          }
        } else {
          ProgressView()
        }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .overlay(alignment: .bottom) {
        if let problem, full == nil, preview != nil {
          ProblemCard(
            title: String(localized: "The full image did not load"), message: problem
          ) {
            Button("Try again") { attempt += 1 }
          }
          .foregroundStyle(Theme.text)
          .frame(maxWidth: 480)
          .padding(16)
        }
      }
      .background(Theme.well, ignoresSafeAreaEdges: .all)
      .toolbarBackgroundVisibility(.hidden, for: .navigationBar)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
      }
    }
    .task(id: attempt) {
      problem = nil
      do {
        full = try await store?.fullImage(of: image.id)
      } catch {
        problem = error.localizedDescription
      }
    }
  }
}

/// SwiftUI has no zoom that keeps the point under the fingers and also scrolls.
private struct ZoomableImage: UIViewRepresentable {
  let image: UIImage

  func makeUIView(context: Context) -> ZoomView { ZoomView() }

  func updateUIView(_ view: ZoomView, context: Context) {
    view.show(image)
  }
}

private final class ZoomView: UIScrollView, UIScrollViewDelegate {
  private let imageView = UIImageView()
  /// The size of the view for which the image has its normal size.
  private var fittedSize = CGSize.zero

  init() {
    super.init(frame: .zero)
    delegate = self
    maximumZoomScale = 6
    showsHorizontalScrollIndicator = false
    showsVerticalScrollIndicator = false
    contentInsetAdjustmentBehavior = .never
    addSubview(imageView)
    let doubleTap = UITapGestureRecognizer(target: self, action: #selector(toggleZoom))
    doubleTap.numberOfTapsRequired = 2
    addGestureRecognizer(doubleTap)
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("Not used") }

  func show(_ image: UIImage) {
    guard imageView.image !== image else { return }
    let hadImage = imageView.image != nil
    imageView.image = image
    // The full image takes the place of the small one, and the zoom stays.
    if !hadImage { fittedSize = .zero }
    setNeedsLayout()
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    if bounds.size != fittedSize, let image = imageView.image, bounds.height > 0 {
      fittedSize = bounds.size
      zoomScale = 1
      let scale = min(bounds.width / image.size.width, bounds.height / image.size.height)
      let size = CGSize(width: image.size.width * scale, height: image.size.height * scale)
      imageView.frame = CGRect(origin: .zero, size: size)
      contentSize = size
    }
    let marginX = max((bounds.width - contentSize.width) / 2, 0)
    let marginY = max((bounds.height - contentSize.height) / 2, 0)
    let insets = UIEdgeInsets(top: marginY, left: marginX, bottom: marginY, right: marginX)
    if contentInset != insets { contentInset = insets }
  }

  func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

  @objc private func toggleZoom(_ tap: UITapGestureRecognizer) {
    guard zoomScale == 1 else {
      setZoomScale(1, animated: true)
      return
    }
    let point = tap.location(in: imageView)
    let size = CGSize(width: bounds.width / 3, height: bounds.height / 3)
    zoom(
      to: CGRect(
        x: point.x - size.width / 2, y: point.y - size.height / 2, width: size.width,
        height: size.height), animated: true)
  }
}
