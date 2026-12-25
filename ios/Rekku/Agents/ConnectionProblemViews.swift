import SwiftUI

/// A connection error that floats over the list, so that the rows never move when a reconnect
/// fails and recovers.
struct ConnectionProblemOverlay: View {
  let message: String?

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      if let message {
        Label {
          Text(message)
            .lineLimit(2)
        } icon: {
          Image(systemName: "exclamationmark.triangle.fill")
            .foregroundStyle(Theme.waiting)
        }
        .font(.footnote)
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .floatingCard()
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
        .padding(.horizontal, 16)
        .padding(.bottom, 12)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .allowsHitTesting(false)
    .animation(.spring(duration: 0.22, bounce: 0), value: message)
  }
}

/// Before the first list arrives from the server.
struct ConnectingListView: View {
  let problem: String?

  var body: some View {
    if let problem {
      ContentUnavailableView {
        Label("Cannot connect to the Mac", systemImage: "wifi.exclamationmark")
      } description: {
        Text("\(problem) Rekku tries again.")
      }
    } else {
      ProgressView("Connecting")
    }
  }
}

struct NotPairedView: View {
  let onPairAgain: () -> Void

  var body: some View {
    ContentUnavailableView {
      Label("This device is not paired", systemImage: "lock")
    } description: {
      Text(
        "The Mac does not accept this device any more. To pair again, click the Rekku icon in the menu bar of the Mac, then **Pair New Device…**"
      )
    } actions: {
      Button("Pair again", action: onPairAgain)
        .buttonStyle(CardButtonStyle(look: .prominent))
    }
  }
}

struct TailscaleRequiredView: View {
  let state: TailnetState
  let hostname: String?
  let onSignIn: (() -> Void)?

  var body: some View {
    switch state {
    case .needsLogin:
      ContentUnavailableView {
        Label("Sign in to Tailscale", systemImage: "network.badge.shield.half.filled")
      } description: {
        Text("Sign in with your Tailscale account to connect to your Mac.")
      } actions: {
        if let onSignIn {
          Button("Sign in to Tailscale", action: onSignIn)
            .buttonStyle(CardButtonStyle(look: .prominent))
        }
      }
    case .needsApproval:
      ContentUnavailableView {
        Label("Device approval required", systemImage: "checkmark.shield")
      } description: {
        Text(
          "Approve \(hostname ?? "this device") in the Tailscale admin console to connect to your Mac."
        )
      }
    case .signedOut:
      ContentUnavailableView {
        Label("Signed out of Tailscale", systemImage: "person.crop.circle.badge.xmark")
      } description: {
        Text("Sign in with your Tailscale account to reconnect to your Mac.")
      } actions: {
        if let onSignIn {
          Button("Sign in to Tailscale", action: onSignIn)
            .buttonStyle(CardButtonStyle(look: .prominent))
        }
      }
    case .failed(let message):
      ContentUnavailableView {
        Label("Tailscale error", systemImage: "exclamationmark.triangle")
      } description: {
        Text(message)
      } actions: {
        if let onSignIn {
          Button("Try again", action: onSignIn)
            .buttonStyle(CardButtonStyle(look: .prominent))
        }
      }
    case .idle, .starting, .running:
      EmptyView()
    }
  }
}

extension ConnectionState {
  var failureMessage: String? {
    guard case .failed(let message) = self else { return nil }
    return message
  }
}
