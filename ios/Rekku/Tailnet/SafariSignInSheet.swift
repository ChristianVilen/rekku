import SafariServices
import SwiftUI

/// Wrapper so a `URL` can drive `.sheet(item:)` cleanly.
struct SignInURL: Identifiable, Equatable {
  let url: URL
  var id: URL { url }
}

/// In-app Safari sheet for Tailscale interactive authentication (`BrowseToURL`).
struct SafariSignInSheet: UIViewControllerRepresentable {
  let url: URL
  let onFinish: () -> Void

  func makeCoordinator() -> Coordinator {
    Coordinator(onFinish: onFinish)
  }

  func makeUIViewController(context: Context) -> SFSafariViewController {
    let controller = SFSafariViewController(url: url)
    controller.dismissButtonStyle = .cancel
    controller.delegate = context.coordinator
    return controller
  }

  func updateUIViewController(_ uiViewController: SFSafariViewController, context: Context) {
    context.coordinator.onFinish = onFinish
  }

  final class Coordinator: NSObject, SFSafariViewControllerDelegate {
    var onFinish: () -> Void

    init(onFinish: @escaping () -> Void) {
      self.onFinish = onFinish
    }

    func safariViewControllerDidFinish(_ controller: SFSafariViewController) {
      onFinish()
    }
  }
}
