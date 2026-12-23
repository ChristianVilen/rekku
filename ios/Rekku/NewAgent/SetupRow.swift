import RekkuProtocol
import SwiftUI

/// A setup without an agent, in the agent list under its project.
struct SetupRow: View {
  let setup: Setup
  let onOpen: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let isStopped = setup.state == .stopped
    let isLarge = dynamicTypeSize.isAccessibilitySize
    Button(action: onOpen) {
      HStack(alignment: isLarge ? .top : .center, spacing: 9) {
        SetupMark(state: setup.state)
        VStack(alignment: .leading, spacing: 1) {
          Text(verbatim: setup.title)
            .fontWeight(isStopped ? .semibold : .regular)
            .foregroundStyle(isStopped ? Theme.strong : Theme.text)
            .lineLimit(isLarge ? 3 : 1)
          Text(detail)
            .font(.footnote)
            .foregroundStyle(isStopped ? Theme.waiting : Theme.muted)
            .lineLimit(isLarge ? 4 : 2)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        if !isLarge, let since = setup.sinceDate {
          AgeText(since: since)
            .foregroundStyle(isStopped ? Theme.waiting : Theme.faint)
        }
      }
      .accessibilityElement(children: .combine)
      .padding(.vertical, 4)
      .frame(maxWidth: .infinity, minHeight: 44)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityHint("Shows the setup")
    .modifier(AgentTreeRow(part: .bottom, isFramed: false))
  }

  private var detail: String {
    switch setup.state {
    case .running, .unknown: setup.step ?? String(localized: "Setting up the worktree")
    case .stopping: String(localized: "Stopping the setup")
    case .stopped: setup.message ?? String(localized: "The setup stopped")
    }
  }
}

/// All about a setup without an agent. An agent's own setup is in its chat.
struct SetupScreen: View {
  let setup: Setup
  let outbox: ActionOutbox
  let canAct: Bool

  @Environment(\.dismiss) private var dismiss

  var body: some View {
    NavigationStack {
      ScrollView {
        VStack(alignment: .leading, spacing: 12) {
          Text(verbatim: setup.project)
            .font(.subheadline)
            .foregroundStyle(Theme.muted)
          SetupStatus(setup: setup)
          if let failure = outbox.failure(of: setup.setup) {
            FailedActionCard(
              failure: failure, canRetry: false, onRetry: {}, onEdit: { _ in },
              onOpenImage: { _ in }, onDismiss: { outbox.dismiss(failure.id) })
          }
          SetupButtons(setup: setup, outbox: outbox, canAct: canAct) { EmptyView() }
            .padding(.horizontal, -10)
          if let output = setup.output, !output.isEmpty {
            CodeBlockView(language: String(localized: "Output"), code: output)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
      }
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text)
      .navigationTitle(setup.title)
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
      }
    }
  }
}
