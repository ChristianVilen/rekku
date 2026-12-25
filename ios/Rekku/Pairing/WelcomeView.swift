import SwiftUI

/// The first screen when this device is not paired: scan the QR code or paste the link.
struct WelcomeView: View {
  let pairing: PairingState
  var tailnet: Tailnet? = nil
  let onPair: (PairingLink) -> Void
  let onCancel: () -> Void

  @State private var showsScanner = false

  var body: some View {
    let isPairing = pairing.isInProgress
    ScrollView {
      VStack(spacing: 32) {
        WelcomeHeader()
        Button {
          showsScanner = true
        } label: {
          Label("Scan QR code", systemImage: "qrcode.viewfinder")
        }
        .buttonStyle(CardButtonStyle(look: .prominent))
        .disabled(isPairing)
        PasteLinkForm(isPairing: isPairing, onPair: onPair)
        PairingStatusView(pairing: pairing, tailnet: tailnet, onCancel: onCancel)
      }
      .padding(24)
      .frame(maxWidth: 520)
      .frame(maxWidth: .infinity)
    }
    .scrollBounceBehavior(.basedOnSize)
    .background(Theme.background, ignoresSafeAreaEdges: .all)
    .sheet(isPresented: $showsScanner) {
      ScannerSheet { link in
        showsScanner = false
        onPair(link)
      }
    }
    .onChange(of: isPairing) {
      // The Camera app can open a link while the scanner is open, which would hide the progress.
      if isPairing { showsScanner = false }
    }
  }
}

private struct WelcomeHeader: View {
  var body: some View {
    VStack(spacing: 12) {
      RekkuMark(lineWidth: 3)
        .frame(width: 64, height: 64)
        .foregroundStyle(Theme.accent)
      Text(verbatim: "Rekku")
        .font(.largeTitle.bold())
        .foregroundStyle(Theme.strong)
      Text(
        "Click the Rekku icon in the menu bar of your Mac, then **Pair New Device…**, and scan the QR code that it shows."
      )
      .multilineTextAlignment(.center)
      .foregroundStyle(Theme.muted)
    }
    .padding(.top, 24)
  }
}

private struct PasteLinkForm: View {
  let isPairing: Bool
  let onPair: (PairingLink) -> Void

  @State private var text = ""
  @State private var isInvalid = false

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Or paste the pairing link")
        .font(.headline)
        .foregroundStyle(Theme.strong)
      TextField(
        "Pairing link", text: $text,
        prompt: Text(verbatim: "rekku://pair?host=…&code=…").foregroundStyle(Theme.muted)
      )
      .padding(.horizontal, 12)
      .frame(minHeight: 44)
      .background(Theme.panel, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(Theme.border, lineWidth: 1)
          .allowsHitTesting(false)
      }
      .keyboardType(.URL)
      .textInputAutocapitalization(.never)
      .autocorrectionDisabled()
      .submitLabel(.go)
      .onSubmit(submit)
      if isInvalid {
        Text("This is not a Rekku pairing link.")
          .font(.footnote)
          .foregroundStyle(Theme.failure)
      }
      Button("Pair with the link", action: submit)
        .buttonStyle(CardButtonStyle())
        .disabled(text.isEmpty || isPairing)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .onChange(of: text) { isInvalid = false }
  }

  private func submit() {
    guard !isPairing else { return }
    guard let link = PairingLink(text: text) else {
      isInvalid = true
      return
    }
    onPair(link)
  }
}

/// What the pairing waits for, with **Cancel**.
struct PairingProgress: View {
  let host: String
  let tailnet: Tailnet?
  let onCancel: () -> Void

  var body: some View {
    VStack(spacing: 16) {
      ProgressView {
        text
          .multilineTextAlignment(.center)
      }
      Button("Cancel", role: .cancel, action: onCancel)
        .buttonStyle(CardButtonStyle())
        .keyboardShortcut(.cancelAction)
    }
  }

  private var text: Text {
    switch tailnet?.state {
    case .needsApproval:
      Text(
        "Approve \(tailnet?.hostname ?? "this device") in the Tailscale admin console to pair with \(host)."
      )
    case .needsLogin:
      Text("Signing in to Tailscale…")
    default:
      Text("Pairing with \(host)")
    }
  }
}

private struct PairingStatusView: View {
  let pairing: PairingState
  let tailnet: Tailnet?
  let onCancel: () -> Void

  var body: some View {
    VStack {
      switch pairing {
      case .idle:
        EmptyView()
      case .inProgress(let host):
        PairingProgress(host: host, tailnet: tailnet, onCancel: onCancel)
      case .failed(let message):
        Label {
          VStack(alignment: .leading, spacing: 4) {
            Text("Pairing failed")
              .font(.headline)
            Text(message)
          }
        } icon: {
          Image(systemName: "exclamationmark.triangle.fill")
        }
        .foregroundStyle(Theme.failure)
        .frame(maxWidth: .infinity, alignment: .leading)
      }
    }
  }
}

extension PairingState {
  fileprivate var isInProgress: Bool {
    guard case .inProgress = self else { return false }
    return true
  }
}

#if DEBUG
  #Preview("Idle") {
    WelcomeView(pairing: .idle, onPair: { _ in }, onCancel: {})
  }

  #Preview("Pairing") {
    WelcomeView(
      pairing: .inProgress(host: PairedHost.demo.host), onPair: { _ in }, onCancel: {})
  }

  #Preview("Failed") {
    WelcomeView(
      pairing: .failed("The pairing code is wrong, used, or too old."), onPair: { _ in },
      onCancel: {})
  }
#endif
