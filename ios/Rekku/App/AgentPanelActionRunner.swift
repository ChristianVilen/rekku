import Foundation
import RekkuProtocol

enum AgentPanelActionRunner {
  @MainActor
  static func perform(_ action: AgentPanelAction) async {
    let request: BackgroundActionRequest
    switch action {
    case .approve(let agent, let requestID, let label):
      request = BackgroundActionRequest(
        agent: agent,
        label: label,
        failureVerb: "allow",
        message: .approve(Approve(id: 0, action: .makeULID(), agent: agent, request: requestID)),
        resolvesRequest: requestID)
    case .deny(let agent, let requestID, let label):
      request = BackgroundActionRequest(
        agent: agent,
        label: label,
        failureVerb: "deny",
        message: .deny(Deny(id: 0, action: .makeULID(), agent: agent, request: requestID)),
        resolvesRequest: requestID)
    }
    await LiveServices.shared.backgroundActions.sendFromLiveActivity(request)
  }
}
