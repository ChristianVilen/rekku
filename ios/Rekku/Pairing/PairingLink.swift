import Foundation

/// The link in the QR code that the Mac shows: `rekku://pair?host=<host>&code=<code>`.
///
/// The scanner, the URL scheme, and the pasted text all make one of these.
struct PairingLink: Equatable, Sendable {
  /// The HTTPS name of the server.
  let host: String
  /// The one-time pairing code.
  let code: String

  init?(url: URL) {
    guard
      let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
      components.scheme?.lowercased() == "rekku",
      components.host?.lowercased() == "pair",
      let host = components.queryItems?.first(where: { $0.name == "host" })?.value,
      let code = components.queryItems?.first(where: { $0.name == "code" })?.value,
      Self.isHostName(host), !code.isEmpty
    else { return nil }
    self.host = host.lowercased()
    self.code = code
  }

  init?(text: String) {
    guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)) else {
      return nil
    }
    self.init(url: url)
  }

  /// Only letters, digits, hyphens, and dots, so the host cannot add a port, a path, or a user
  /// to the URLs that the app makes from it.
  private static func isHostName(_ text: String) -> Bool {
    !text.isEmpty
      && text.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == ".") }
  }
}
