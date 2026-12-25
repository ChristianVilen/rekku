import AVFoundation
import SwiftUI
import VisionKit

/// The camera scanner for the pairing QR code, or a message when the camera cannot scan.
struct ScannerSheet: View {
  let onScan: (PairingLink) -> Void

  @Environment(\.dismiss) private var dismiss
  @State private var access = CameraAccess.checking

  var body: some View {
    NavigationStack {
      ScannerContent(access: $access, onScan: onScan)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Theme.background, ignoresSafeAreaEdges: .all)
        .navigationTitle("Scan QR code")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) {
            Button("Cancel", role: .cancel) { dismiss() }
          }
        }
    }
    .task { access = await CameraAccess.check() }
  }
}

private struct ScannerContent: View {
  @Binding var access: CameraAccess
  let onScan: (PairingLink) -> Void

  @Environment(\.openURL) private var openURL

  var body: some View {
    switch access {
    case .checking:
      ProgressView()
    case .ready:
      QRScanner(onScan: onScan) { access = CameraAccess.isAuthorized ? .failed : .denied }
        .ignoresSafeArea()
    case .failed:
      ContentUnavailableView {
        Label("The scanner does not work now", systemImage: "exclamationmark.triangle")
      } description: {
        Text("Another app can use the camera. Try again, or paste the pairing link.")
      } actions: {
        Button("Try again") { access = .ready }
          .buttonStyle(CardButtonStyle(look: .prominent))
      }
    case .unsupported:
      ContentUnavailableView(
        "Scanning is not available", systemImage: "camera",
        description: Text(
          "This device cannot scan codes in the app. Scan the code with the Camera app, or paste the pairing link."
        ))
    case .denied:
      ContentUnavailableView {
        Label("No camera access", systemImage: "video.slash")
      } description: {
        Text("Allow camera access for Rekku in Settings, or paste the pairing link.")
      } actions: {
        Button("Open Settings") {
          if let url = URL(string: UIApplication.openSettingsURLString) { openURL(url) }
        }
        .buttonStyle(CardButtonStyle(look: .prominent))
      }
    }
  }
}

private enum CameraAccess {
  case checking
  case ready
  case unsupported
  case denied
  /// The scanner did not start or stopped, but the app has access to the camera.
  case failed

  static var isAuthorized: Bool {
    AVCaptureDevice.authorizationStatus(for: .video) == .authorized
  }

  @MainActor
  static func check() async -> CameraAccess {
    guard DataScannerViewController.isSupported else { return .unsupported }
    switch AVCaptureDevice.authorizationStatus(for: .video) {
    case .authorized: return .ready
    case .notDetermined: return await AVCaptureDevice.requestAccess(for: .video) ? .ready : .denied
    default: return .denied
    }
  }
}
