import RekkuProtocol
import SwiftUI
import WebKit

/// The web page of a dev server over the full screen.
struct PreviewScreen: View {
  @State private var model: PreviewModel
  @State private var isNarrow = false
  @Environment(\.dismiss) private var dismiss

  init(target: PreviewTarget, connection: ServerConnection, tailnet: Tailnet?) {
    _model = State(
      initialValue: PreviewModel(target: target, connection: connection, tailnet: tailnet))
  }

  var body: some View {
    NavigationStack {
      ZStack {
        PreviewPage(model: model)
          // The web view keeps its content away from the edges and the keyboard by itself.
          .ignoresSafeArea(edges: [.horizontal, .bottom])
        PreviewNotice(phase: model.phase) { model.reload() }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .overlay(alignment: .top) {
        PreviewProgressLine(model: model).ignoresSafeArea(edges: .horizontal)
      }
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .navigationBarTitleDisplayMode(.inline)
      .toolbarBackground(Theme.panel, for: .navigationBar)
      .toolbarBackgroundVisibility(.visible, for: .navigationBar)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
        // In the narrowest window on iPad, the bar drops a title that asks for its full width. It
        // measures an item only one time, so the short title is another item.
        if isNarrow {
          ToolbarItem(placement: .principal) {
            PreviewTitle(server: model.target.server).frame(idealWidth: 60)
          }
        } else {
          ToolbarItem(placement: .principal) {
            PreviewTitle(server: model.target.server)
          }
        }
        ToolbarItemGroup(placement: .topBarTrailing) {
          // The colour of the bar hides that a button is off.
          Button("Back", systemImage: "chevron.backward") { model.goBack() }
            .disabled(!model.canGoBack)
            .foregroundStyle(model.canGoBack ? Theme.strong : Theme.border)
          Button("Forward", systemImage: "chevron.forward") { model.goForward() }
            .disabled(!model.canGoForward)
            .foregroundStyle(model.canGoForward ? Theme.strong : Theme.border)
          Button("Reload", systemImage: "arrow.clockwise") { model.reload() }
            .keyboardShortcut("r", modifiers: .command)
        }
      }
    }
    .onGeometryChange(for: Bool.self) {
      $0.size.width < 385
    } action: {
      isNarrow = $0
    }
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
    .task(id: model.circumstances) { await model.update() }
  }
}

private struct PreviewTitle: View {
  let server: DevServer

  var body: some View {
    VStack(alignment: .leading, spacing: 1) {
      Text(verbatim: server.address)
        .font(.headline)
        .foregroundStyle(Theme.strong)
        .minimumScaleFactor(0.75)
        // The port is the important part.
        .truncationMode(.head)
        .accessibilityAddTraits(.isHeader)
      if let command = server.command {
        Text(verbatim: command)
          .font(.caption)
          .foregroundStyle(Theme.muted)
      }
    }
    .lineLimit(1)
    // A navigation bar does not grow with the text.
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }
}

/// A view of its own, because the progress changes often.
private struct PreviewProgressLine: View {
  let model: PreviewModel

  var body: some View {
    ZStack(alignment: .leading) {
      Rectangle()
        .fill(Theme.border)
        .frame(height: 1)
        .frame(maxHeight: .infinity, alignment: .top)
      if model.isLoading {
        Rectangle()
          .fill(Theme.accent)
          .scaleEffect(x: model.progress, anchor: .leading)
          .animation(.easeOut(duration: 0.2), value: model.progress)
          .transition(.opacity)
      }
    }
    .frame(height: 2)
    .animation(.easeOut(duration: 0.2), value: model.isLoading)
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}

/// Covers the page until something of it is there, and after a failure.
private struct PreviewNotice: View {
  let phase: PreviewModel.Phase
  let onRetry: () -> Void

  var body: some View {
    switch phase {
    case .shown:
      EmptyView()
    case .opening:
      ProgressView("Opening the preview")
        .modifier(CoversPage())
    case .failed(let reason):
      ContentUnavailableView {
        Label("Cannot show the preview", systemImage: "globe")
      } description: {
        Text(reason)
      } actions: {
        Button("Try again", action: onRetry)
          .buttonStyle(CardButtonStyle(look: .prominent))
      }
      .modifier(CoversPage())
    }
  }
}

private struct CoversPage: ViewModifier {
  func body(content: Content) -> some View {
    content
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Theme.background, ignoresSafeAreaEdges: .all)
  }
}

/// The web view, when there is one. It closes the model when the screen goes away. `onDisappear`
/// would also do that when the page opens the camera for an upload.
private struct PreviewPage: UIViewControllerRepresentable {
  let model: PreviewModel

  func makeCoordinator() -> PreviewModel { model }

  func makeUIViewController(context: Context) -> UIViewController {
    let controller = UIViewController()
    model.dialogs.presenter = controller
    return controller
  }

  func updateUIViewController(_ controller: UIViewController, context: Context) {
    guard let view = controller.view else { return }
    // `PreviewNotice` covers it.
    view.accessibilityElementsHidden = model.phase != .shown
    guard let page = model.page, page.superview == nil else { return }
    page.frame = view.bounds
    page.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    view.addSubview(page)
  }

  static func dismantleUIViewController(_ controller: UIViewController, coordinator: PreviewModel) {
    coordinator.close()
  }
}
