import RekkuProtocol
import SwiftUI

/// The model, the effort, and the mode of one agent. Each has a page with its values, where one tap
/// changes it. Above them is the list of the owner's prompts, and below them are the limits of the
/// plan.
struct AgentSettingsSheet: View {
  let settings: AgentSettingsModel
  let agentTitle: String
  let kind: AgentKind?
  let usage: PlanUsage?
  let canAct: Bool
  /// `nil` when the server cannot list the prompts of a chat.
  let onLoadPrompts: PromptListModel.Load?
  let onOpenPrompt: (SentPrompt) -> Void

  @State private var path: [SettingPage] = []
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    NavigationStack(path: $path) {
      SettingsOverview(
        settings: settings, usage: usage, canAct: canAct, hasPrompts: onLoadPrompts != nil
      )
      .navigationTitle("Agent settings")
      .navigationSubtitle(Text(verbatim: agentTitle))
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
      }
      .navigationDestination(for: SettingPage.self) { page in
        Group {
          switch page {
          case .model: ModelPage(settings: settings) { path = [] }
          case .effort: EffortPage(settings: settings) { path = [] }
          case .mode:
            ModePage(settings: settings, restartsForBypass: kind == .agy) { path = [] }
          case .prompts:
            if let onLoadPrompts {
              PromptsPage(load: onLoadPrompts) { prompt in
                dismiss()
                onOpenPrompt(prompt)
              }
            }
          }
        }
        .disabled(!canAct && page != .prompts)
        .navigationTitle(page.title)
        .navigationBarTitleDisplayMode(.inline)
      }
    }
    .presentationDetents([.medium, .large])
    .presentationDragIndicator(.visible)
    .onAppear { settings.sheetDidOpen() }
    .onDisappear { settings.sheetDidClose() }
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

private enum SettingPage {
  case model, effort, mode, prompts

  var title: LocalizedStringKey {
    switch self {
    case .model: "Model"
    case .effort: "Effort"
    case .mode: "Mode"
    case .prompts: "Your prompts"
    }
  }
}

// MARK: - Overview

private struct SettingsOverview: View {
  let settings: AgentSettingsModel
  let usage: PlanUsage?
  let canAct: Bool
  let hasPrompts: Bool

  var body: some View {
    List {
      if hasPrompts {
        Section {
          NavigationLink(value: SettingPage.prompts) {
            Label(SettingPage.prompts.title, systemImage: "text.bubble")
              .foregroundStyle(Theme.strong)
          }
        }
        .themedRows()
      }
      if settings.reported == nil {
        ProgressView("Loading the settings")
          .frame(maxWidth: .infinity)
          .listRowBackground(Color.clear)
      } else {
        SettingFailures(failures: settings.failures)
        Section {
          SettingLink(
            page: .model, now: settings.model.now.map(settings.modelName),
            next: settings.model.next.map(settings.modelName), when: settings.model.when,
            isOff: settings.models.isEmpty)
          SettingLink(
            page: .effort, now: settings.effort.now.map(EffortName.text),
            next: settings.effort.next.map(EffortName.text), when: settings.effort.when,
            unknownText: settings.efforts == [] ? "None for this model" : "Not known",
            isOff: settings.efforts?.isEmpty ?? true)
          SettingLink(
            page: .mode, now: settings.mode.now?.name, next: settings.mode.next?.name,
            when: settings.mode.when, isOff: settings.modes.isEmpty)
        } footer: {
          if !canAct {
            Text("No connection to Chasm")
          } else if settings.models.isEmpty {
            Text("The agent has not listed its models yet.")
          }
        }
        .themedRows()
      }
      if let usage { UsageSection(plan: usage) }
    }
    .listStyle(.insetGrouped)
    .themedForm()
  }
}

/// A setting with its value, and with the value that comes next: "Default → Plan".
private struct SettingLink: View {
  let page: SettingPage
  let now: String?
  let next: String?
  /// `nil` while the choice is on its way.
  let when: SettingTime?
  var unknownText: LocalizedStringKey = "Not known"
  /// `true` when there is nothing to choose.
  let isOff: Bool

  var body: some View {
    if isOff {
      content
    } else {
      NavigationLink(value: page) { content }
    }
  }

  private var content: some View {
    VStack(alignment: .leading, spacing: 3) {
      Text(page.title)
        .font(.subheadline)
        .foregroundStyle(Theme.muted)
      value
        .foregroundStyle(Theme.strong)
        .accessibilityLabel(spokenValue)
      if next != nil {
        Text(when?.text ?? String(localized: "Sending…"))
          .font(.footnote)
          .foregroundStyle(Theme.waiting)
      }
    }
    .padding(.vertical, 2)
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }

  private var value: Text {
    switch (now, next) {
    case (let now?, let next?): Text("\(now) → \(Text(verbatim: next).fontWeight(.semibold))")
    case (nil, let value?), (let value?, nil): Text(verbatim: value)
    case (nil, nil): Text(unknownText)
    }
  }

  private var spokenValue: Text {
    guard let now, let next else { return value }
    return Text("\(now), changes to \(next)")
  }
}

/// Why the last choices did not work.
private struct SettingFailures: View {
  let failures: [ActionOutbox.Entry]

  var body: some View {
    if !failures.isEmpty {
      Section {
        ForEach(failures) { failure in
          let title = String(localized: "“\(failure.action.summary)” failed")
          let message = failure.problem?.message ?? ""
          Label {
            VStack(alignment: .leading, spacing: 2) {
              Text(title)
                .fontWeight(.semibold)
              Text(message)
            }
          } icon: {
            Image(systemName: "exclamationmark.triangle.fill")
              .foregroundStyle(Theme.waiting)
          }
          .font(.footnote)
          .accessibilityElement(children: .combine)
          .onAppear {
            AccessibilityNotification.Announcement("\(title). \(message)").post()
          }
        }
      }
      .themedRows()
    }
  }
}

// MARK: - Pages

private struct ModelPage: View {
  let settings: AgentSettingsModel
  let onDone: () -> Void

  var body: some View {
    SettingList {
      ForEach(settings.models) { model in
        SettingRow(
          name: model.name, detail: model.description,
          isSelected: model.model == settings.model.latest
        ) {
          settings.choose(model: model)
          onDone()
        }
      }
    } footer: {
      if settings.models.isEmpty { Text("The agent has not listed its models yet.") }
    }
  }
}

private struct EffortPage: View {
  let settings: AgentSettingsModel
  let onDone: () -> Void

  var body: some View {
    SettingList {
      ForEach(settings.efforts ?? [], id: \.self) { effort in
        SettingRow(
          name: EffortName.text(for: effort), isSelected: effort == settings.effort.latest
        ) {
          settings.choose(effort: effort)
          onDone()
        }
      }
    } footer: {
      if settings.efforts?.isEmpty ?? true { Text("There is no effort to choose.") }
    }
  }
}

private struct ModePage: View {
  let settings: AgentSettingsModel
  /// `true` for Antigravity.
  let restartsForBypass: Bool
  let onDone: () -> Void

  @State private var asksForBypass = false

  var body: some View {
    SettingList {
      ForEach(settings.modes) { choice in
        let isSelected = choice.mode == settings.mode.latest
        SettingRow(
          name: choice.mode.name, detail: choice.mode.explanation, off: choice.off,
          isSelected: isSelected, isDangerous: choice.mode == .bypass
        ) {
          if choice.mode == .bypass, !isSelected {
            asksForBypass = true
          } else {
            settings.choose(mode: choice.mode)
            onDone()
          }
        }
        // Here and not on the list, because the dialog points at the view that has it.
        .confirmationDialog(
          "Turn on Bypass permissions?",
          isPresented: choice.mode == .bypass ? $asksForBypass : .constant(false),
          titleVisibility: .visible
        ) {
          Button("Bypass permissions", role: .destructive) {
            settings.choose(mode: .bypass)
            onDone()
          }
        } message: {
          if restartsForBypass {
            Text(
              "The agent runs every command and makes every change without asking you. Antigravity restarts for this."
            )
          } else {
            Text("The agent runs every command and makes every change without asking you.")
          }
        }
      }
    } footer: {
      if restartsForBypass {
        Text("Antigravity restarts for a change to or from Bypass permissions.")
      }
    }
  }
}

private struct SettingList<Rows: View, Footer: View>: View {
  @ViewBuilder let rows: Rows
  @ViewBuilder let footer: Footer

  var body: some View {
    List {
      Section {
        rows
      } footer: {
        footer
      }
      .listRowBackground(Theme.background)
      .listRowSeparatorTint(Theme.border)
    }
    .listStyle(.insetGrouped)
    .themedForm()
  }
}

private struct SettingRow: View {
  let name: String
  var detail: String? = nil
  /// Why the owner cannot choose this value.
  var off: String? = nil
  let isSelected: Bool
  var isDangerous = false
  let action: () -> Void

  @Environment(\.isEnabled) private var isEnabled

  var body: some View {
    Button(action: action) {
      HStack(spacing: 12) {
        VStack(alignment: .leading, spacing: 2) {
          Group {
            Text(verbatim: name)
              .fontWeight(isSelected ? .semibold : .regular)
              .foregroundStyle(isDangerous ? Theme.failure : Theme.strong)
            if let detail {
              Text(verbatim: detail)
                .font(.footnote)
                .foregroundStyle(Theme.muted)
            }
          }
          .opacity(isEnabled && off == nil ? 1 : 0.5)
          if let off {
            Text(verbatim: off)
              .font(.footnote)
              .foregroundStyle(Theme.waiting)
          }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        Image(systemName: "checkmark")
          .fontWeight(.semibold)
          .foregroundStyle(Theme.accent)
          .opacity(isSelected ? 1 : 0)
          .accessibilityHidden(true)
      }
      .contentShape(.rect)
    }
    .buttonStyle(SettingRowStyle())
    .disabled(off != nil)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
  }
}

/// Unlike `plain`, it does not dim a row that is off: the reason must stay easy to read.
private struct SettingRowStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .opacity(configuration.isPressed ? 0.6 : 1)
  }
}
