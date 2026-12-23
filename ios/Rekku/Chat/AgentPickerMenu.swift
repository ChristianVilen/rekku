import RekkuProtocol
import SwiftUI

/// A menu with all agents, grouped by project.
struct AgentPickerMenu: View {
  let title: LocalizedStringKey
  let systemImage: String
  let projects: [AgentProject]
  let excluded: Set<AgentID>
  let onSelect: (AgentID) -> Void

  var body: some View {
    Menu(title, systemImage: systemImage) {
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
