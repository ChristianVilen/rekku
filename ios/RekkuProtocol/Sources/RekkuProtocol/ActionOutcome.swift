import Foundation

/// What the answer to an action means. An action goes over the WebSocket or with
/// `POST /v1/action`, and the server refuses it with the same codes on both.
public enum ActionOutcome: Equatable, Sendable {
  case done
  /// The server or Chasm did not take the action, but can take it later. It can also have run, if
  /// only the answer got lost. Chasm runs an action ID one time, so the same ID is safe to repeat.
  case tryAgain
  /// The request, the turn, or the like is not open any more.
  case outdated(String)
  case failed(String)

  public init(refusal code: ErrorCode, message: String) {
    switch code {
    case .chasmUnavailable: self = .tryAgain
    case .outdated: self = .outdated(message)
    default: self = .failed(message)
    }
  }

  /// The outcome of `POST /v1/action`. The checks before the handler answer without an
  /// `ActionError`.
  public init(status: Int, body: Data) {
    if (200..<300).contains(status) {
      self = .done
      return
    }
    if let error = try? JSONDecoder().decode(ActionError.self, from: body) {
      self.init(refusal: error.code, message: error.message)
      return
    }
    switch status {
    case 429, 502, 503, 504: self = .tryAgain
    case 401: self = .failed("The Mac does not know this device any more.")
    case 403: self = .failed("The Mac does not accept the Tailscale login of this device.")
    default: self = .failed("The server answered with HTTP status \(status).")
    }
  }
}
