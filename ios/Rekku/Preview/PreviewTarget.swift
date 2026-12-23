import Foundation
import RekkuProtocol

/// The dev server that a preview shows.
struct PreviewTarget: Hashable, Identifiable {
  let agent: AgentID
  let server: DevServer

  var id: Self { self }
}

extension DevServer {
  /// The address on the Mac, for example `localhost:5173`.
  var address: String { "localhost:\(port)" }
}

/// Where a page comes from. Only the origin of the dev server loads in the preview.
struct PreviewOrigin: Equatable {
  let scheme: String
  let host: String
  let port: Int?

  init?(_ url: URL) {
    guard let scheme = url.scheme?.lowercased(), let host = url.host()?.lowercased(),
      !host.isEmpty
    else { return nil }
    self.scheme = scheme
    self.host = host
    port = url.port ?? Self.defaultPorts[scheme]
  }

  private static let defaultPorts = ["http": 80, "https": 443]
}

/// What the preview does with a page that wants to load.
enum PreviewNavigation: Equatable {
  case load
  /// Another site. It can open in Safari after a question.
  case offerSafari
  /// Everything else, above all `rekku://`: a page must never control the app.
  case ignore

  init(to url: URL?, isSubframe: Bool, origin: PreviewOrigin) {
    guard let url, let scheme = url.scheme?.lowercased() else {
      self = .ignore
      return
    }
    let isWebSite = scheme == "http" || scheme == "https"
    if PreviewOrigin(url) == origin || scheme == "blob" || url.absoluteString == "about:blank" {
      self = .load
    } else if isSubframe {
      self = isWebSite || scheme == "about" || scheme == "data" ? .load : .ignore
    } else {
      self = isWebSite && PreviewOrigin(url) != nil ? .offerSafari : .ignore
    }
  }
}
