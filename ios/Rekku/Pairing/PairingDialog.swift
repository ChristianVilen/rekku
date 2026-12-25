import SwiftUI
import UIKit

/// What the app says about a pairing over everything else.
enum PairingDialog: Equatable {
  /// A link from outside the app waits for the owner's answer.
  case question(PairingLink)
  case progress(host: String)
  case failure(String)
}

struct PairingDialogActions {
  let onPair: (PairingLink) -> Void
  let onCancelQuestion: () -> Void
  let onCancelPairing: () -> Void
  let onDismissFailure: () -> Void
}

extension View {
  /// Shows the dialog in its own window, so it shows over any sheet, cover, or dialog, and what the
  /// owner had open stays open.
  func pairingDialog(
    _ dialog: PairingDialog?, currentHost: String?, tailnet: Tailnet?,
    actions: PairingDialogActions
  ) -> some View {
    background {
      PairingDialogPresenter(
        dialog: dialog, currentHost: currentHost, tailnet: tailnet, actions: actions
      )
      .accessibilityHidden(true)
    }
  }
}

/// It looks like an alert, but it is not one: a system alert adds hyphens to a long host name and
/// hides its end when the text is large. Here **Pair** is always below the end of the host.
private struct PairingDialogView: View {
  let dialog: PairingDialog
  let currentHost: String?
  let tailnet: Tailnet?
  let actions: PairingDialogActions

  var body: some View {
    let card = PairingDialogCard(
      dialog: dialog, currentHost: currentHost, tailnet: tailnet, actions: actions)
    ViewThatFits(in: .vertical) {
      card
      ScrollView { card }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Theme.shade.opacity(0.5), ignoresSafeAreaEdges: .all)
    .accessibilityAction(.escape) {
      switch dialog {
      case .question: actions.onCancelQuestion()
      case .progress: actions.onCancelPairing()
      case .failure: actions.onDismissFailure()
      }
    }
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

private struct PairingDialogCard: View {
  let dialog: PairingDialog
  let currentHost: String?
  let tailnet: Tailnet?
  let actions: PairingDialogActions

  var body: some View {
    VStack(alignment: .leading, spacing: 16) {
      switch dialog {
      case .question(let link):
        PairingQuestion(
          host: link.host, currentHost: currentHost, onPair: { actions.onPair(link) },
          onCancel: actions.onCancelQuestion)
      case .progress(let host):
        PairingProgress(host: host, tailnet: tailnet, onCancel: actions.onCancelPairing)
          .frame(maxWidth: .infinity)
      case .failure(let message):
        PairingFailure(message: message, onDismiss: actions.onDismissFailure)
      }
    }
    .font(.callout)
    .fixedSize(horizontal: false, vertical: true)
    .padding(20)
    .background(Theme.panel, in: .rect(cornerRadius: 28))
    .overlay {
      RoundedRectangle(cornerRadius: 28)
        .strokeBorder(Theme.border, lineWidth: 1)
        .allowsHitTesting(false)
    }
    .frame(maxWidth: 360)
    .padding(20)
    .frame(maxWidth: .infinity)
  }
}

private struct PairingQuestion: View {
  let host: String
  let currentHost: String?
  let onPair: () -> Void
  let onCancel: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    DialogTitle("Pair with this Mac?")
    Text(verbatim: breakableHost)
      .font(.callout.monospaced())
      .foregroundStyle(Theme.strong)
      .accessibilityLabel(Text(verbatim: host))
    Text("Pair only if you just made this code on your own Mac.")
    if let currentHost {
      Text("The new Mac replaces \(currentHost) in the app.")
    }
    buttonLayout {
      Button("Cancel", role: .cancel, action: onCancel)
        .buttonStyle(CardButtonStyle())
        .keyboardShortcut(.cancelAction)
      Button("Pair", action: onPair)
        .buttonStyle(CardButtonStyle(look: .prominent))
    }
  }

  private var buttonLayout: AnyLayout {
    dynamicTypeSize.isAccessibilitySize
      ? AnyLayout(VStackLayout(spacing: 12)) : AnyLayout(HStackLayout(spacing: 12))
  }

  /// A zero-width space after each character lets the name wrap anywhere, without a hyphen that
  /// is not part of it.
  private var breakableHost: String {
    host.map(String.init).joined(separator: "\u{200B}")
  }
}

private struct PairingFailure: View {
  let message: String
  let onDismiss: () -> Void

  var body: some View {
    DialogTitle("Pairing failed")
    Text(message)
    Button("OK", action: onDismiss)
      .buttonStyle(CardButtonStyle(look: .prominent))
      .keyboardShortcut(.defaultAction)
  }
}

private struct DialogTitle: View {
  let title: LocalizedStringKey

  init(_ title: LocalizedStringKey) {
    self.title = title
  }

  var body: some View {
    Text(title)
      .font(.headline)
      .foregroundStyle(Theme.strong)
      .accessibilityAddTraits(.isHeader)
  }
}

private struct PairingDialogPresenter: UIViewRepresentable {
  let dialog: PairingDialog?
  let currentHost: String?
  let tailnet: Tailnet?
  let actions: PairingDialogActions

  func makeUIView(context: Context) -> PairingDialogAnchor {
    PairingDialogAnchor()
  }

  func updateUIView(_ anchor: PairingDialogAnchor, context: Context) {
    anchor.content = dialog.map {
      PairingDialogView(
        dialog: $0, currentHost: currentHost, tailnet: tailnet, actions: actions)
    }
    anchor.update()
  }

  static func dismantleUIView(_ anchor: PairingDialogAnchor, coordinator: ()) {
    anchor.close()
  }
}

private final class PairingDialogAnchor: UIView {
  /// `nil` when there is nothing to show.
  var content: PairingDialogView?
  /// Kept because a full-screen cover takes this view out of its window.
  private weak var scene: UIWindowScene?
  private weak var previousKeyWindow: UIWindow?
  private var dialogWindow: UIWindow?
  private var controller: UIHostingController<PairingDialogView>?

  override func didMoveToWindow() {
    super.didMoveToWindow()
    if let scene = window?.windowScene { self.scene = scene }
    update()
  }

  func update() {
    guard let content else {
      close()
      return
    }
    if let controller {
      let isNew = controller.rootView.dialog != content.dialog
      controller.rootView = content
      if isNew { UIAccessibility.post(notification: .screenChanged, argument: nil) }
      return
    }
    guard let scene else { return }
    let controller = UIHostingController(rootView: content)
    controller.view.backgroundColor = .clear
    let window = UIWindow(windowScene: scene)
    window.windowLevel = .alert
    window.accessibilityViewIsModal = true
    window.rootViewController = controller
    previousKeyWindow = scene.keyWindow
    dialogWindow = window
    self.controller = controller
    // The key window gets the keyboard, so a text field below the dialog loses it.
    window.makeKeyAndVisible()
    UIAccessibility.post(notification: .screenChanged, argument: nil)
  }

  func close() {
    guard let dialogWindow else { return }
    self.dialogWindow = nil
    controller = nil
    dialogWindow.isHidden = true
    previousKeyWindow?.makeKey()
  }
}

#if DEBUG
  extension PairingDialogView {
    fileprivate init(_ dialog: PairingDialog) {
      self.init(
        dialog: dialog, currentHost: PairedHost.demo.host, tailnet: nil,
        actions: PairingDialogActions(
          onPair: { _ in }, onCancelQuestion: {}, onCancelPairing: {}, onDismissFailure: {}))
    }
  }

  #Preview("Question") {
    if let link = PairingLink(text: "rekku://pair?host=rekku.example.ts.net&code=DEMO") {
      PairingDialogView(.question(link))
    }
  }

  #Preview("Progress") {
    PairingDialogView(.progress(host: "rekku.example.ts.net"))
  }

  #Preview("Failure") {
    PairingDialogView(.failure("The server did not answer in time."))
  }
#endif
