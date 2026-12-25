import SwiftUI
import VisionKit

/// The VisionKit data scanner, for QR codes only. It reports the first Rekku pairing link and
/// ignores other codes.
struct QRScanner: UIViewControllerRepresentable {
  let onScan: (PairingLink) -> Void
  /// Called when the scanner cannot start, for example when the camera is restricted.
  let onCameraUnavailable: () -> Void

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
      context.coordinator.didFail = true
      let onCameraUnavailable = onCameraUnavailable
      Task { @MainActor in onCameraUnavailable() }
    }
  }

  func makeCoordinator() -> Coordinator {
    Coordinator(onScan: onScan)
  }

  final class Coordinator: DataScannerViewControllerDelegate {
    var onScan: (PairingLink) -> Void
    private(set) var didScan = false
    var didFail = false

    init(onScan: @escaping (PairingLink) -> Void) {
      self.onScan = onScan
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
