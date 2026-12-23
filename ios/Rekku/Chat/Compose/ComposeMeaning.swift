import RekkuProtocol
import SwiftUI

/// What **Send** does with the text of the compose box. The app takes it when it draws the button,
/// and passes it on with the tap, so a tap does what the button said.
enum ComposeMeaning: Equatable {
  case prompt
  case denyReason(OpenRequest)
  case ownAnswer(OpenRequest)
  /// The owner must answer the request with its card. The text stays in the box.
  case blocked(OpenRequest)

  /// `request` is the open request that the card shows.
  init(request: OpenRequest?) {
    guard let request else {
      self = .prompt
      return
    }
    switch request.kind {
    case .approval where request.takesReason:
      self = .denyReason(request)
    case .question where request.questions?.count == 1 && request.questions?[0].ownAnswer == true:
      self = .ownAnswer(request)
    default:
      self = .blocked(request)
    }
  }

  /// `nil` for a prompt.
  var requestID: RequestID? {
    switch self {
    case .prompt: nil
    case .denyReason(let request), .ownAnswer(let request), .blocked(let request): request.request
    }
  }

  func placeholder(isTurnRunning: Bool) -> LocalizedStringKey {
    switch self {
    case .prompt: isTurnRunning ? "Steer the agent" : "Prompt"
    case .denyReason: "Deny with a reason"
    case .ownAnswer: "Or answer in your own words"
    case .blocked: "Answer the request first"
    }
  }
}
