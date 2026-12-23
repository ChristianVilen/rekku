import RekkuProtocol
import SwiftUI

/// Opens the dev server of an agent, or a menu when the agent has more than one. For a toolbar and
/// for a context menu.
struct OpenPreviewButton: View {
  let agent: AgentID
  let previews: [DevServer]
  let onOpen: (PreviewTarget) -> Void

  var body: some View {
    if previews.count == 1, let server = previews.first {
      Button("Open preview", systemImage: "globe") { open(server) }
    } else {
      Menu("Open preview", systemImage: "globe") {
        ForEach(previews) { server in
          Button {
            open(server)
          } label: {
            Text(verbatim: server.address)
            if let command = server.command { Text(verbatim: command) }
          }
        }
      }
    }
  }

  private func open(_ server: DevServer) {
    onOpen(PreviewTarget(agent: agent, server: server))
  }
}
