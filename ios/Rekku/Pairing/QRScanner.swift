import SwiftUI
import VisionKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "pairing")

/// The VisionKit data scanner, for QR codes only. It reports the first Rekku pairing link and
/// ignores other codes.
struct QRScanner: UIViewControllerRepresentable {
  let onScan: (PairingLink) -> Void
  /// Called one time when the scanner cannot start or stops by itself.
  let onUnavailable: () -> Void

  func makeUIViewController(context: Context) -> DataScannerViewController {
    let scanner = DataScannerViewController(
      recognizedDataTypes: [.barcode(symbologies: [.qr])],
      qualityLevel: .balanced,
      recognizesMultipleItems: false,
      isHighFrameRateTrackingEnabled: false,
      isPinchToZoomEnabled: true,
      isGuidanceEnabled: true,
      isHighlightingEnabled: true)
    scanner.delegate = context.coordinator
    return scanner
  }

  func updateUIViewController(_ scanner: DataScannerViewController, context: Context) {
    context.coordinator.onScan = onScan
    guard !scanner.isScanning, !context.coordinator.didScan, !context.coordinator.didFail else {
      return
    }
    do {
      try scanner.startScanning()
      // Without zoom, people hold the phone closer to the code than the camera can focus.
      scanner.zoomFactor = min(max(2, scanner.minZoomFactor), scanner.maxZoomFactor)
    } catch {
      context.coordinator.fail(with: error)
    }
  }

  func makeCoordinator() -> Coordinator {
    Coordinator(onScan: onScan, onUnavailable: onUnavailable)
  }

  final class Coordinator: DataScannerViewControllerDelegate {
    var onScan: (PairingLink) -> Void
    private let onUnavailable: () -> Void
    private(set) var didScan = false
    private(set) var didFail = false

    init(onScan: @escaping (PairingLink) -> Void, onUnavailable: @escaping () -> Void) {
      self.onScan = onScan
      self.onUnavailable = onUnavailable
    }

    func fail(with error: any Error) {
      guard !didScan, !didFail else { return }
      didFail = true
      logger.error("The scanner failed: \(error.localizedDescription, privacy: .public)")
      // SwiftUI allows no change of its state while it updates the view.
      Task { onUnavailable() }
    }

    func dataScanner(
      _ dataScanner: DataScannerViewController,
      becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable
    ) {
      fail(with: error)
    }

    func dataScanner(
      _ dataScanner: DataScannerViewController, didAdd addedItems: [RecognizedItem],
      allItems: [RecognizedItem]
    ) {
      guard !didScan else { return }
      for item in addedItems {
        guard case .barcode(let code) = item,
          let text = code.payloadStringValue,
          let link = PairingLink(text: text)
        else { continue }
        didScan = true
        dataScanner.stopScanning()
        onScan(link)
        return
      }
    }
  }
}
