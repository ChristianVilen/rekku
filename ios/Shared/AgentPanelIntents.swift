import AppIntents
import Foundation
import RekkuProtocol

enum AgentPanelAction: Sendable {
  case approve(agent: AgentID, request: RequestID, label: String)
  case deny(agent: AgentID, request: RequestID, label: String)
}

struct ApproveRequestIntent: LiveActivityIntent {
  static let title: LocalizedStringResource = "Allow Request"
  static let openAppWhenRun: Bool = false
  static let isDiscoverable: Bool = false
  static let authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication

  @Parameter(title: "Agent")
  var agent: String

  @Parameter(title: "Request")
  var request: String

  @Parameter(title: "Label")
  var label: String

  init() {}

  init(agent: AgentID, request: RequestID, label: String) {
    self.agent = agent.rawValue
    self.request = request.rawValue
    self.label = label
  }

  func perform() async throws -> some IntentResult {
    await AgentPanelActionRunner.perform(
      .approve(
        agent: AgentID(rawValue: agent),
        request: RequestID(rawValue: request),
        label: label))
    return .result()
  }
}

struct DenyRequestIntent: LiveActivityIntent {
  static let title: LocalizedStringResource = "Deny Request"
  static let openAppWhenRun: Bool = false
  static let isDiscoverable: Bool = false
  static let authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication

  @Parameter(title: "Agent")
  var agent: String

  @Parameter(title: "Request")
  var request: String

  @Parameter(title: "Label")
  var label: String

  init() {}

  init(agent: AgentID, request: RequestID, label: String) {
    self.agent = agent.rawValue
    self.request = request.rawValue
    self.label = label
  }

  func perform() async throws -> some IntentResult {
    await AgentPanelActionRunner.perform(
      .deny(
        agent: AgentID(rawValue: agent),
        request: RequestID(rawValue: request),
        label: label))
    return .result()
  }
}
