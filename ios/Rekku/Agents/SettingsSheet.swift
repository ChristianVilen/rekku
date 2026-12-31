import RekkuProtocol
import SwiftUI
import UIKit

struct SettingsSheet: View {
  let host: PairedHost
  let hostname: String?
  var serverVersion: String? = nil
  let isConnected: Bool
  let awake: Awake?
  let push: PushManager
  let liveActivity: LiveActivityManager
  let onSetAwake: (Int) -> Void
  let onUnpair: () -> Void
  var tailnet: Tailnet? = nil
  var onSignOutOfTailscale: (() -> Void)? = nil

  @Environment(\.dismiss) private var dismiss
  @State private var confirmsUnpair = false
  @State private var confirmsTailscaleSignOut = false

  var body: some View {
    NavigationStack {
      Form {
        Group { sections }
          .themedRows()
      }
      .themedForm()
      .navigationTitle("Settings")
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .confirmationAction) {
          Button("Done") { dismiss() }
        }
      }
      .confirmationDialog(
        "Unpair this device?", isPresented: $confirmsUnpair, titleVisibility: .visible
      ) {
        Button("Unpair", role: .destructive) {
          dismiss()
          onUnpair()
        }
      } message: {
        Text("To connect again, you need a new pairing code from the Mac.")
      }
      .confirmationDialog(
        "Sign out of Tailscale?", isPresented: $confirmsTailscaleSignOut, titleVisibility: .visible
      ) {
        Button("Sign out", role: .destructive) {
          dismiss()
          onSignOutOfTailscale?()
        }
      } message: {
        Text("This logs out the embedded Tailscale node and deletes its local state.")
      }
    }
  }

  @ViewBuilder private var sections: some View {
    Section("Mac") {
      if let hostname {
        LabeledContent("Name", value: hostname)
      }
      LabeledContent("Server", value: host.host)
      LabeledContent("Device ID", value: host.deviceId)
        .textSelection(.enabled)
    }
    KeepAwakeSection(awake: awake, isConnected: isConnected, onSetAwake: onSetAwake)
    NotificationsSection(push: push, liveActivity: liveActivity)
    Section("Quick Prompts") {
      NavigationLink("Edit quick prompts") {
        QuickPromptsSettingsView()
      }
    }
    if let tailnet, onSignOutOfTailscale != nil {
      TailscaleSettingsSection(tailnet: tailnet) {
        confirmsTailscaleSignOut = true
      }
    }
    Section {
      Button("Unpair this device", role: .destructive) { confirmsUnpair = true }
    } footer: {
      Text(
        "This deletes the token on this device. To remove the device on the Mac too, click the Rekku icon in the menu bar there."
      )
    }
    Section("About") {
      LabeledContent("App", value: Self.appVersion)
      if let serverVersion {
        LabeledContent("Mac server", value: serverVersion)
      }
    }
  }

  private static var appVersion: String {
    let info = Bundle.main.infoDictionary
    let version = info?["CFBundleShortVersionString"] as? String ?? "?"
    let build = info?["CFBundleVersion"] as? String ?? "?"
    return "\(version) (\(build))"
  }
}

private struct KeepAwakeSection: View {
  let awake: Awake?
  let isConnected: Bool
  let onSetAwake: (Int) -> Void

  private static let manualDurationSeconds = 7200

  var body: some View {
    Section {
      statusRow
      Button("Keep awake 2 h") {
        onSetAwake(Self.manualDurationSeconds)
      }
      .disabled(!isConnected)
      if awake?.manualUntil != nil {
        Button("Turn off timer") {
          onSetAwake(0)
        }
        .disabled(!isConnected)
      }
    } header: {
      Text("Keep Awake")
    } footer: {
      Text(
        "Keep your Mac awake manually with a timer. Closing the lid still sleeps the Mac."
      )
    }
  }

  @ViewBuilder
  private var statusRow: some View {
    if let awake {
      if awake.active {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
          Image(systemName: "cup.and.saucer.fill")
            .foregroundStyle(Theme.accent)
            .accessibilityHidden(true)
          VStack(alignment: .leading, spacing: 2) {
            if awake.activeAgents > 0 {
              Text("Keeping Mac awake for ^[\(awake.activeAgents) active agent](inflect: true)")
            } else {
              Text("Keeping Mac awake")
            }
            if let until = awake.manualUntilDate {
              TimelineView(.periodic(from: .now, by: 1)) { context in
                if until > context.date {
                  Text(
                    "Manual timer: \(Text(timerInterval: context.date...until, countsDown: true).monospacedDigit()) remaining"
                  )
                  .font(.subheadline)
                  .foregroundStyle(Theme.muted)
                }
              }
            }
          }
        }
        .accessibilityElement(children: .combine)
      } else {
        Label("Mac can sleep normally", systemImage: "moon.zzz")
          .foregroundStyle(Theme.muted)
      }
    } else if !isConnected {
      Label("Not connected", systemImage: "wifi.slash")
        .foregroundStyle(Theme.muted)
    } else {
      HStack(spacing: 10) {
        ProgressView()
        Text("Checking status…")
          .foregroundStyle(Theme.muted)
      }
    }
  }
}

private struct NotificationsSection: View {
  @Bindable var push: PushManager
  @Bindable var liveActivity: LiveActivityManager
  @Environment(\.openURL) private var openURL

  var body: some View {
    Section {
      if liveActivity.isSupported {
        Toggle("Live Activity", isOn: $liveActivity.userEnabled)
        if liveActivity.userEnabled && !liveActivity.systemEnabled {
          Text("Live Activities are turned off in iOS Settings.")
            .foregroundStyle(Theme.muted)
          if let url = URL(string: UIApplication.openSettingsURLString) {
            Button("Open Settings") {
              openURL(url)
            }
          }
        }
      }
      Toggle("Push notifications", isOn: $push.pushEnabled)
      if push.pushEnabled {
        if push.authorizationStatus == .notDetermined {
          Button("Enable notifications") {
            push.requestPermission()
          }
        } else if push.authorizationStatus == .denied {
          Text("Notifications are turned off in iOS Settings.")
            .foregroundStyle(Theme.muted)
          if let url = URL(string: UIApplication.openNotificationSettingsURLString) {
            Button("Open Settings") {
              openURL(url)
            }
          }
        }
        Toggle("Send when at Mac", isOn: $push.notifyAlways)
        Toggle("Notify when done", isOn: $push.notifyDone)
      }
    } header: {
      Text("Notifications")
    } footer: {
      Text(
        "Live Activity shows running agents on the Lock Screen and Dynamic Island. Push notifications are sent when the Mac is locked or idle for 5 minutes, and never while Rekku is open on this device. Both pause when you close Rekku or leave it unused for 4 hours."
      )
    }
  }
}

private struct TailscaleSettingsSection: View {
  let tailnet: Tailnet
  let onRequestSignOut: () -> Void

  var body: some View {
    Section {
      LabeledContent("Node", value: tailnet.hostname)
      Button("Sign out of Tailscale", role: .destructive, action: onRequestSignOut)
        .disabled(!tailnet.canSignOut)
    } header: {
      Text("Tailscale")
    } footer: {
      Text(
        "Signs out this device's embedded Tailscale node and deletes its local state. Your paired Mac stays saved."
      )
    }
  }
}

#if DEBUG
  #Preview("Disconnected") {
    SettingsSheet(
      host: .demo,
      hostname: "Demo Mac",
      isConnected: false,
      awake: nil,
      push: .memory(authorizationStatus: .notDetermined),
      liveActivity: .memory(),
      onSetAwake: { _ in },
      onUnpair: {},
      tailnet: Tailnet(hostname: "rekku-iphone"),
      onSignOutOfTailscale: {})
  }

  #Preview("Inactive") {
    SettingsSheet(
      host: .demo,
      hostname: "Demo Mac",
      isConnected: true,
      awake: Awake(active: false, activeAgents: 0),
      push: .memory(authorizationStatus: .notDetermined),
      liveActivity: .memory(),
      onSetAwake: { _ in },
      onUnpair: {})
  }

  #Preview("Active (agents + timer)") {
    SettingsSheet(
      host: .demo,
      hostname: "Demo Mac",
      isConnected: true,
      awake: Awake(
        active: true,
        activeAgents: 2,
        manualUntil: Int(Date.now.addingTimeInterval(5400).timeIntervalSince1970)),
      push: .memory(authorizationStatus: .authorized),
      liveActivity: .memory(isSupported: true, systemEnabled: true),
      onSetAwake: { _ in },
      onUnpair: {})
  }

  #Preview("Active (timer only)") {
    SettingsSheet(
      host: .demo,
      hostname: "Demo Mac",
      isConnected: true,
      awake: Awake(
        active: true,
        activeAgents: 0,
        manualUntil: Int(Date.now.addingTimeInterval(3600).timeIntervalSince1970)),
      push: .memory(authorizationStatus: .denied),
      liveActivity: .memory(isSupported: true, systemEnabled: false),
      onSetAwake: { _ in },
      onUnpair: {})
  }
#endif
