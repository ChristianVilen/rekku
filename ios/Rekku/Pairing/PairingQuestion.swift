import SwiftUI
import UIKit

extension View {
  /// Asks before the app pairs with a link from outside the app. The question has its own window,
  /// so it shows over any sheet, cover, or dialog, and what the owner had open stays open.
  func pairingQuestion(
    _ link: PairingLink?, currentHost: String?, onPair: @escaping (PairingLink) -> Void,
    onCancel: @escaping () -> Void
  ) -> some View {
    background {
      PairingQuestionPresenter(
        link: link, currentHost: currentHost, onPair: onPair, onCancel: onCancel
      )
      .accessibilityHidden(true)
    }
  }
}

/// It looks like an alert, but it is not one: a system alert adds hyphens to a long host name and
/// hides its end when the text is large. Here **Pair** is always below the end of the host.
private struct PairingQuestionView: View {
  let host: String
  let currentHost: String?
  let onPair: () -> Void
  let onCancel: () -> Void

  var body: some View {
    let card = PairingQuestionCard(
      host: host, currentHost: currentHost, onPair: onPair, onCancel: onCancel)
    ViewThatFits(in: .vertical) {
      card
      ScrollView { card }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(.black.opacity(0.5), ignoresSafeAreaEdges: .all)
    .accessibilityAction(.escape, onCancel)
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

private struct PairingQuestionCard: View {
  let host: String
  let currentHost: String?
  let onPair: () -> Void
  let onCancel: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    VStack(alignment: .leading, spacing: 16) {
      Text("Pair with this Mac?")
        .font(.headline)
        .foregroundStyle(Theme.strong)
        .accessibilityAddTraits(.isHeader)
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

private struct PairingQuestionPresenter: UIViewRepresentable {
  let link: PairingLink?
  let currentHost: String?
  let onPair: (PairingLink) -> Void
  let onCancel: () -> Void

  func makeUIView(context: Context) -> PairingQuestionAnchor {
    PairingQuestionAnchor()
  }

  func updateUIView(_ anchor: PairingQuestionAnchor, context: Context) {
    anchor.question = self
    anchor.update()
  }

  static func dismantleUIView(_ anchor: PairingQuestionAnchor, coordinator: ()) {
    anchor.close()
  }
}

private final class PairingQuestionAnchor: UIView {
  var question: PairingQuestionPresenter?
  /// Kept because a full-screen cover takes this view out of its window.
  private weak var scene: UIWindowScene?
  private weak var previousKeyWindow: UIWindow?
  private var questionWindow: UIWindow?

  override func didMoveToWindow() {
    super.didMoveToWindow()
    if let scene = window?.windowScene { self.scene = scene }
    update()
  }

  func update() {
    guard let question, let link = question.link else {
      close()
      return
    }
    guard questionWindow == nil, let scene else { return }
    let controller = UIHostingController(
      rootView: PairingQuestionView(
        host: link.host, currentHost: question.currentHost,
        onPair: { question.onPair(link) }, onCancel: question.onCancel))
    controller.view.backgroundColor = .clear
    let window = UIWindow(windowScene: scene)
    window.windowLevel = .alert
    window.accessibilityViewIsModal = true
    window.rootViewController = controller
    previousKeyWindow = scene.keyWindow
    questionWindow = window
    // The key window gets the keyboard, so a text field below the question loses it.
    window.makeKeyAndVisible()
    UIAccessibility.post(notification: .screenChanged, argument: nil)
  }

  func close() {
    guard let questionWindow else { return }
    self.questionWindow = nil
    questionWindow.isHidden = true
    previousKeyWindow?.makeKey()
  }
}

#if DEBUG
  #Preview("Paired") {
    PairingQuestionView(
      host: "rekku.example.ts.net", currentHost: PairedHost.demo.host, onPair: {}, onCancel: {})
  }
#endif
