import Foundation
import RekkuProtocol

enum AgentPanelActionRunner {
  @MainActor
  static func perform(_ action: AgentPanelAction) async {
    let request: BackgroundActionRequest
    switch action {
    case .approve(let agent, let requestID, let label):
      guard !agent.rawValue.isEmpty && !requestID.rawValue.isEmpty else { return }
      request = BackgroundActionRequest(
        .approve(request: requestID, always: false), for: agent, label: label)
    case .deny(let agent, let requestID, let label):
      guard !agent.rawValue.isEmpty && !requestID.rawValue.isEmpty else { return }
      request = BackgroundActionRequest(
        .deny(request: requestID, reason: nil), for: agent, label: label)
    }
    await LiveServices.shared.backgroundActions.send(request)
  }
}
