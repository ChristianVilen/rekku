import CoreImage.CIFilterBuiltins
import SwiftUI

struct QRCodeView: View {
  let text: String

  private static let context = CIContext()

  var body: some View {
    if let cgImage = Self.makeQRImage(from: text) {
      Image(decorative: cgImage, scale: 1)
        .interpolation(.none)
        .resizable()
        .scaledToFit()
        .frame(width: 256, height: 256)
        .padding(12)
        .background(.white, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    } else {
      ContentUnavailableView(
        "QR Unavailable",
        systemImage: "qrcode",
        description: Text("Could not generate pairing QR code.")
      )
      .frame(width: 280, height: 280)
    }
  }

  private static func makeQRImage(from text: String) -> CGImage? {
    let filter = CIFilter.qrCodeGenerator()
    filter.message = Data(text.utf8)
    filter.correctionLevel = "M"
    guard let outputImage = filter.outputImage else { return nil }
    return context.createCGImage(outputImage, from: outputImage.extent)
  }
}
