import RekkuProtocol
import SwiftUI

/// The state of the connection, small enough for a toolbar. Stays quiet when connected.
struct ConnectionStatusView: View {
  let connection: ServerConnection

  @State private var showsPopover = false

  var body: some View {
    Group {
      if let indicator = StatusIndicator(state: connection.displayState) {
        Button {
          showsPopover = true
        } label: {
          switch indicator {
          case .connecting:
            ProgressView()
          case .failed:
            Image(systemName: "exclamationmark.triangle.fill")
              .foregroundStyle(Theme.waiting)
          case .unauthorized:
            Image(systemName: "lock.fill")
              .foregroundStyle(Theme.failure)
          }
        }
        .accessibilityLabel(indicator.accessibilityLabel)
        .popover(isPresented: $showsPopover) {
          ConnectionStatusPopover(indicator: indicator) {
            showsPopover = false
            connection.reconnect()
          }
          .presentationCompactAdaptation(.popover)
        }
      }
    }
    .onChange(of: connection.displayState) { _, newState in
      if newState == .connected || newState == .idle {
        showsPopover = false
      }
    }
  }
}

extension View {
  func connectionToolbar(
    connection: ServerConnection,
    preferredUsageKind: AgentKind? = nil,
    onOpenSettings: @escaping () -> Void
  ) -> some View {
    modifier(
      ConnectionToolbarModifier(
        connection: connection,
        preferredUsageKind: preferredUsageKind,
        onOpenSettings: onOpenSettings))
  }
}

private struct ConnectionToolbarModifier: ViewModifier {
  let connection: ServerConnection
  let preferredUsageKind: AgentKind?
  let onOpenSettings: () -> Void

  @State private var showsUsage = false

  func body(content: Content) -> some View {
    content
      .toolbar {
        if connection.displayState != .connected, connection.displayState != .idle {
          ToolbarItem(placement: .topBarLeading) {
            ConnectionStatusView(connection: connection)
          }
        } else if !connection.plans.isEmpty {
          ToolbarItem(placement: .topBarLeading) {
            PlanUsageToolbarButton(plans: connection.plans, preferredKind: preferredUsageKind) {
              showsUsage = true
            }
          }
        }
        ToolbarItem(placement: .topBarTrailing) {
          Button("Settings", systemImage: "gearshape", action: onOpenSettings)
        }
      }
      .sheet(isPresented: $showsUsage) {
        PlanUsageSheet(plans: connection.plans)
      }
  }
}

private enum StatusIndicator {
  case connecting
  case failed(String)
  case unauthorized

  init?(state: ConnectionState) {
    switch state {
    case .idle, .connected: return nil
    case .connecting: self = .connecting
    case .failed(let message): self = .failed(message)
    case .unauthorized: self = .unauthorized
    }
  }

  var accessibilityLabel: Text {
    switch self {
    case .connecting: Text("Connecting")
    case .failed(let message): Text("Connection failed: \(message)")
    case .unauthorized: Text("This device is not paired")
    }
  }
}

private struct ConnectionStatusPopover: View {
  let indicator: StatusIndicator
  let onReconnect: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 10) {
      Text(title)
        .font(.headline)
        .foregroundStyle(Theme.strong)
      Text(detail)
        .font(.subheadline)
        .foregroundStyle(Theme.soft)
        .fixedSize(horizontal: false, vertical: true)
      if case .unauthorized = indicator {
      } else {
        Button("Reconnect now", action: onReconnect)
          .buttonStyle(CardButtonStyle(look: .prominent))
      }
    }
    .padding()
    .frame(maxWidth: 280, alignment: .leading)
    .presentationBackground(Theme.panel)
  }

  private var title: String {
    switch indicator {
    case .connecting: "Connecting to Mac"
    case .failed: "Connection failed"
    case .unauthorized: "Not paired"
    }
  }

  private var detail: String {
    switch indicator {
    case .connecting: "Waiting for the Mac to answer."
    case .failed(let message): message
    case .unauthorized: "The Mac does not accept this device any more."
    }
  }
}
