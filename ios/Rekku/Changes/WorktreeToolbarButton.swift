import RekkuProtocol
import SwiftUI

/// Opens the changes or the preview of an agent from the toolbar of its chat. When the agent has
/// both, it is one button with a menu, so that the title keeps its space.
struct WorktreeToolbarButton: View {
  let agent: Agent
  let onOpenChanges: (AgentID) -> Void
  let onOpenPreview: (PreviewTarget) -> Void

  var body: some View {
    let previews = agent.previews ?? []
    if agent.hasChanges, !previews.isEmpty {
      Menu("Changes and preview", systemImage: "ellipsis") {
        changesButton
        OpenPreviewButton(agent: agent.agent, previews: previews, onOpen: onOpenPreview)
      }
    } else if agent.hasChanges {
      changesButton
    } else {
      OpenPreviewButton(agent: agent.agent, previews: previews, onOpen: onOpenPreview)
    }
  }

  private var changesButton: some View {
    Button("Changes", systemImage: "plus.forwardslash.minus") { onOpenChanges(agent.agent) }
  }
}
