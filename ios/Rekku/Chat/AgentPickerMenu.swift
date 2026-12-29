import RekkuProtocol
import SwiftUI

/// A menu with all agents, grouped by project, plus chat-backed automation runs.
struct AgentPickerMenu: View {
  let title: LocalizedStringKey
  let systemImage: String
  let projects: [AgentProject]
  var automations: [AutomationRun] = []
  let excluded: Set<AgentID>
  let onSelect: (AgentID) -> Void

  var body: some View {
    let automationChats = automations.filter {
      guard let chat = $0.chat else { return false }
      return !excluded.contains(chat.agent)
    }
    Menu(title, systemImage: systemImage) {
      if !automationChats.isEmpty {
        Section("Automations") {
          ForEach(automationChats) { run in
            if let chat = run.chat {
              Button {
                onSelect(chat.agent)
              } label: {
                Label(run.name, systemImage: chat.status.symbolName)
                if !run.project.isEmpty { Text(verbatim: run.project) }
              }
            }
          }
        }
      }
      ForEach(projects) { project in
        Section(project.name) {
          ForEach(project.agents) { agent in
            if !excluded.contains(agent.agent) {
              Button {
                onSelect(agent.agent)
              } label: {
                Label(agent.chatTitle, systemImage: agent.status.symbolName)
                if agent.chatTitle != agent.branchTitle { Text(agent.branchTitle) }
              }
            }
          }
        }
      }
    }
  }
}
