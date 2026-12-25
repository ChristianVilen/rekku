import AppKit
import SwiftUI

struct MenuBarContentView: View {
  let model: MenuBarModel

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      ServerSectionView(
        serverState: model.serverState,
        serverStatus: model.serverStatus,
        agentState: model.agentState,
        isChangingAgent: model.isChangingAgent,
        onStart: { Task { await model.startServer() } },
        onStop: { Task { await model.stopServer() } },
        onOpenLoginItems: { model.openLoginItems() },
        onShowLog: { model.showLog() }
      )

      if let errorMessage = model.errorMessage {
        Text(errorMessage)
          .font(.caption)
          .foregroundStyle(.red)
          .fixedSize(horizontal: false, vertical: true)
      }

      if model.isServerRunning {
        Divider()

        KeepAwakeSectionView(
          awake: model.awake,
          onSetAwake: { seconds in Task { await model.setAwake(seconds: seconds) } },
          onTurnOff: { Task { await model.turnOffAwake() } }
        )

        Divider()

        PairingSectionView(
          pairCode: model.pairCode,
          onStartPairing: { Task { await model.startPairing() } },
          onDismissPairing: { model.dismissPairing() }
        )

        Divider()

        PairedDevicesSectionView(
          devices: model.devices,
          onRemoveDevice: { id in Task { await model.removeDevice(id) } }
        )
      }

      Divider()

      MenuBarFooterView(
        isServerRunning: model.isServerRunning,
        isLoading: model.isLoading,
        onRefresh: { Task { await model.refresh() } },
        onQuit: { NSApplication.shared.terminate(nil) }
      )
    }
    .padding(14)
    .frame(width: 320)
    .task {
      await model.refresh()
    }
  }
}

private struct ServerSectionView: View {
  let serverState: ServerState
  let serverStatus: ServerStatus?
  let agentState: LaunchAgentState
  let isChangingAgent: Bool
  let onStart: () -> Void
  let onStop: () -> Void
  let onOpenLoginItems: () -> Void
  let onShowLog: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      HStack(alignment: .center, spacing: 8) {
        Circle()
          .fill(statusColor)
          .frame(width: 9, height: 9)

        VStack(alignment: .leading, spacing: 2) {
          Text(statusTitle)
            .font(.headline)
          if serverState == .running, let serverStatus {
            Text(serverStatus.host)
              .font(.caption)
              .foregroundStyle(.secondary)
              .textSelection(.enabled)
          }
        }

        Spacer(minLength: 8)

        actionButton
      }

      switch serverState {
      case .running:
        if let serverStatus {
          runningDetails(serverStatus)
        }
      case .starting(let signIn?):
        explanation("Sign in with your own Tailscale account to start the server.")
        Link("Sign in to Tailscale", destination: signIn)
          .buttonStyle(.borderedProminent)
          .controlSize(.small)
      case .starting(nil):
        explanation("The server connects to Tailscale.")
      case .notResponding:
        explanation("The server does not answer. The log can say why.")
        Button("Show Log", action: onShowLog)
          .controlSize(.small)
      case .requiresApproval:
        explanation(
          "Enable Rekku in Login Items & Extensions so the background server can start.")
      case .stopped:
        EmptyView()
      }
    }
  }

  @ViewBuilder
  private func runningDetails(_ serverStatus: ServerStatus) -> some View {
    HStack(spacing: 12) {
      if !serverStatus.owner.isEmpty {
        Label(serverStatus.owner, systemImage: "person")
          .lineLimit(1)
          .truncationMode(.middle)
      }
      Spacer(minLength: 4)
      Text("v\(serverStatus.version) · PID \(String(serverStatus.pid))")
        .monospacedDigit()
    }
    .font(.caption)
    .foregroundStyle(.secondary)

    if let chasmWarning {
      Text(chasmWarning)
        .font(.caption)
        .foregroundStyle(.orange)
        .textSelection(.enabled)
        .fixedSize(horizontal: false, vertical: true)
    }
  }

  private func explanation(_ text: LocalizedStringKey) -> some View {
    Text(text)
      .font(.caption)
      .foregroundStyle(.secondary)
      .fixedSize(horizontal: false, vertical: true)
  }

  private var chasmWarning: String? {
    switch serverStatus?.chasm {
    case nil, "connected":
      nil
    case "connecting":
      serverStatus?.chasmMessage ?? "Connecting to Chasm"
    case "outdated":
      serverStatus?.chasmMessage ?? "Chasm was updated. Run `just chasm-bridge`."
    default:
      serverStatus?.chasmMessage
    }
  }

  private var statusColor: Color {
    switch serverState {
    case .running: .green
    case .starting, .requiresApproval: .orange
    case .notResponding: .red
    case .stopped: .secondary
    }
  }

  private var statusTitle: String {
    switch serverState {
    case .running: "Server Running"
    case .starting(nil): "Server Starting"
    case .starting: "Sign-In Required"
    case .notResponding: "Not Responding"
    case .requiresApproval: "Approval Required"
    case .stopped: "Server Stopped"
    }
  }

  @ViewBuilder
  private var actionButton: some View {
    if agentState == .enabled {
      Button("Stop", action: onStop)
        .controlSize(.small)
        .disabled(isChangingAgent)
    } else {
      switch serverState {
      case .running, .starting, .notResponding:
        Text("Running externally")
          .font(.caption)
          .foregroundStyle(.secondary)
      case .requiresApproval:
        Button("Open Login Items", action: onOpenLoginItems)
          .controlSize(.small)
      case .stopped:
        Button("Start", action: onStart)
          .controlSize(.small)
          .buttonStyle(.borderedProminent)
          .disabled(isChangingAgent)
      }
    }
  }
}

private struct KeepAwakeSectionView: View {
  let awake: AwakeStatus?
  let onSetAwake: (Int) -> Void
  let onTurnOff: () -> Void

  private static let presets: [(label: String, seconds: Int)] = [
    ("30m", 30 * 60),
    ("1h", 60 * 60),
    ("2h", 2 * 60 * 60),
    ("4h", 4 * 60 * 60),
  ]

  var body: some View {
    if let manualUntil = awake?.manualUntil {
      let now = Date()
      let scheduleDates = manualUntil > now ? [now, manualUntil] : [manualUntil]
      TimelineView(.explicit(scheduleDates)) { context in
        let activeManualUntil = manualUntil > context.date ? manualUntil : nil
        sectionContent(
          now: context.date,
          activeAgents: awake?.activeAgents ?? 0,
          manualUntil: activeManualUntil
        )
      }
    } else {
      sectionContent(
        now: Date(),
        activeAgents: awake?.activeAgents ?? 0,
        manualUntil: nil
      )
    }
  }

  private func sectionContent(
    now: Date,
    activeAgents: Int,
    manualUntil: Date?
  ) -> some View {
    let isAwake = manualUntil != nil

    return VStack(alignment: .leading, spacing: 8) {
      HStack(spacing: 6) {
        Image(systemName: isAwake ? "bolt.fill" : "moon")
          .foregroundStyle(isAwake ? .yellow : .secondary)
        Text("Keep Awake")
          .font(.subheadline.weight(.semibold))
      }

      VStack(alignment: .leading, spacing: 2) {
        if let manualUntil {
          HStack(spacing: 4) {
            Text("Manual timer:")
            Text(timerInterval: now...manualUntil, countsDown: true)
              .monospacedDigit()
          }
          .font(.caption)
          .foregroundStyle(.secondary)
        } else {
          Text("Mac can sleep normally")
            .font(.caption)
            .foregroundStyle(.secondary)
        }
      }

      HStack(spacing: 6) {
        ForEach(Self.presets, id: \.seconds) { preset in
          Button(preset.label) {
            onSetAwake(preset.seconds)
          }
          .controlSize(.small)
        }

        if manualUntil != nil {
          Spacer(minLength: 4)
          Button("Off", action: onTurnOff)
            .controlSize(.small)
        }
      }
    }
  }
}

private struct PairingSectionView: View {
  let pairCode: PairCode?
  let onStartPairing: () -> Void
  let onDismissPairing: () -> Void

  @State private var copied = false

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      if let pairCode {
        let now = Date()
        let scheduleDates = pairCode.expires > now ? [now, pairCode.expires] : [pairCode.expires]
        TimelineView(.explicit(scheduleDates)) { context in
          let now = context.date
          let isExpired = pairCode.expires <= now

          VStack(spacing: 10) {
            QRCodeView(text: pairCode.url)
              .opacity(isExpired ? 0.25 : 1)

            Text(pairCode.code)
              .font(.title3.monospaced().weight(.semibold))
              .foregroundStyle(isExpired ? .secondary : .primary)
              .textSelection(.enabled)

            if isExpired {
              Text("Code expired")
                .font(.caption)
                .foregroundStyle(.orange)
            } else {
              HStack(spacing: 4) {
                Text("Expires in")
                Text(timerInterval: now...pairCode.expires, countsDown: true)
                  .monospacedDigit()
              }
              .font(.caption)
              .foregroundStyle(.secondary)
            }

            HStack(spacing: 8) {
              if isExpired {
                Button("New Code", action: onStartPairing)
                  .controlSize(.small)
                  .buttonStyle(.borderedProminent)

                Button("Dismiss", action: onDismissPairing)
                  .controlSize(.small)
              } else {
                Button(copied ? "Copied" : "Copy Link") {
                  NSPasteboard.general.clearContents()
                  NSPasteboard.general.setString(pairCode.url, forType: .string)
                  copied = true
                }
                .controlSize(.small)

                Button("Done", action: onDismissPairing)
                  .controlSize(.small)
                  .buttonStyle(.borderedProminent)
              }
            }
          }
          .frame(maxWidth: .infinity)
        }
        .onChange(of: pairCode.code) {
          copied = false
        }
      } else {
        Button("Pair New Device…", action: onStartPairing)
          .frame(maxWidth: .infinity)
          .controlSize(.regular)
      }
    }
  }
}

private struct PairedDevicesSectionView: View {
  let devices: [PairedDevice]
  let onRemoveDevice: (String) -> Void

  @State private var confirmingRemovalID: String?

  var body: some View {
    VStack(alignment: .leading, spacing: 6) {
      Text("Paired Devices")
        .font(.subheadline.weight(.semibold))

      if devices.isEmpty {
        Text("No devices paired yet.")
          .font(.caption)
          .foregroundStyle(.secondary)
      } else {
        VStack(alignment: .leading, spacing: 8) {
          ForEach(devices) { device in
            PairedDeviceRow(
              device: device,
              isConfirmingRemoval: confirmingRemovalID == device.id,
              onRequestRemoval: { confirmingRemovalID = device.id },
              onCancelRemoval: { confirmingRemovalID = nil },
              onConfirmRemoval: {
                confirmingRemovalID = nil
                onRemoveDevice(device.id)
              }
            )
          }
        }
      }
    }
  }
}

private struct PairedDeviceRow: View {
  let device: PairedDevice
  let isConfirmingRemoval: Bool
  let onRequestRemoval: () -> Void
  let onCancelRemoval: () -> Void
  let onConfirmRemoval: () -> Void

  var body: some View {
    HStack(alignment: .center, spacing: 8) {
      VStack(alignment: .leading, spacing: 2) {
        Text(device.name)
          .font(.callout)
          .lineLimit(1)
        HStack(spacing: 4) {
          Text(device.id)
            .font(.caption2.monospaced())
          Text("·")
          if let lastSeen = device.lastSeen {
            Text("Seen \(lastSeen, format: .relative(presentation: .named))")
          } else {
            Text("Paired \(device.pairedAt, format: .relative(presentation: .named))")
          }
        }
        .font(.caption2)
        .foregroundStyle(.secondary)
        .lineLimit(1)
      }

      Spacer(minLength: 4)

      if isConfirmingRemoval {
        HStack(spacing: 4) {
          Button("Cancel", action: onCancelRemoval)
            .controlSize(.mini)
          Button("Remove", role: .destructive, action: onConfirmRemoval)
            .controlSize(.mini)
        }
      } else {
        Button(role: .destructive, action: onRequestRemoval) {
          Image(systemName: "trash")
        }
        .buttonStyle(.borderless)
        .controlSize(.small)
        .help("Remove \(device.name)")
      }
    }
  }
}

private struct MenuBarFooterView: View {
  let isServerRunning: Bool
  let isLoading: Bool
  let onRefresh: () -> Void
  let onQuit: () -> Void

  var body: some View {
    HStack(alignment: .center, spacing: 8) {
      Button("Refresh", action: onRefresh)
        .controlSize(.small)
        .disabled(isLoading)

      Spacer(minLength: 4)

      if isServerRunning {
        Text("Server keeps running")
          .font(.caption2)
          .foregroundStyle(.tertiary)
      }

      Button("Quit", action: onQuit)
        .controlSize(.small)
    }
  }
}

#if DEBUG
  #Preview("Running") {
    let client = MockControlClient()
    let model = MenuBarModel(
      client: client,
      launchAgent: MockLaunchAgent(status: .enabled),
      serverStatus: ServerStatus(
        version: "0.1.0",
        pid: 48210,
        started: Date().addingTimeInterval(-3600 * 3),
        host: "rekku.tail1234.ts.net",
        owner: "christian@example.com",
        devices: 2
      ),
      awake: AwakeStatus(
        active: true,
        activeAgents: 2,
        manualUntil: Date().addingTimeInterval(3600)
      ),
      devices: [
        PairedDevice(
          id: "dev_iphone16",
          name: "Christian's iPhone",
          pairedAt: Date().addingTimeInterval(-86400 * 5),
          lastSeen: Date().addingTimeInterval(-180)
        ),
        PairedDevice(
          id: "dev_ipadpro",
          name: "iPad Pro",
          pairedAt: Date().addingTimeInterval(-86400 * 12),
          lastSeen: nil
        ),
      ]
    )
    MenuBarContentView(model: model)
  }

  #Preview("Pairing QR") {
    let client = MockControlClient()
    let model = MenuBarModel(
      client: client,
      launchAgent: MockLaunchAgent(status: .enabled),
      serverStatus: ServerStatus(
        version: "0.1.0",
        pid: 48210,
        started: Date().addingTimeInterval(-3600),
        host: "rekku.tail1234.ts.net",
        owner: "christian@example.com",
        devices: 1
      ),
      awake: AwakeStatus(active: false, activeAgents: 0, manualUntil: nil),
      devices: [
        PairedDevice(
          id: "dev_iphone16",
          name: "Christian's iPhone",
          pairedAt: Date().addingTimeInterval(-86400 * 2),
          lastSeen: Date().addingTimeInterval(-60)
        )
      ],
      pairCode: PairCode(
        code: "K7M2P9QX",
        expires: Date().addingTimeInterval(280),
        url: "rekku://pair?host=rekku.tail1234.ts.net&code=K7M2P9QX"
      )
    )
    MenuBarContentView(model: model)
  }

  #Preview("Sign in") {
    let status = ServerStatus(
      version: "0.1.0",
      pid: 48210,
      started: Date(),
      host: "",
      owner: "",
      devices: 0,
      state: "starting",
      signInURL: URL(string: "https://login.tailscale.com/a/example")
    )
    let model = MenuBarModel(
      client: MockControlClient(serverStatus: status),
      launchAgent: MockLaunchAgent(status: .enabled),
      serverStatus: status,
      awake: nil,
      devices: []
    )
    MenuBarContentView(model: model)
  }

  #Preview("Not responding") {
    let model = MenuBarModel(
      client: MockControlClient(serverStatus: nil),
      launchAgent: MockLaunchAgent(status: .enabled),
      serverStatus: nil,
      awake: nil,
      devices: []
    )
    MenuBarContentView(model: model)
  }

  #Preview("Stopped") {
    let client = MockControlClient(serverStatus: nil)
    let model = MenuBarModel(
      client: client,
      launchAgent: MockLaunchAgent(status: .notRegistered),
      serverStatus: nil,
      awake: nil,
      devices: []
    )
    MenuBarContentView(model: model)
  }
#endif
