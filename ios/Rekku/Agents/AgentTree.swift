import RekkuProtocol
import SwiftUI

/// The agents as a tree with the levels of Chasm's sidebar: project, branch, chat, subagents.
struct AgentTree: View {
  let projects: [AgentProject]
  let snoozed: [Agent]
  let automations: [AutomationRun]
  /// The setups of new worktrees that have no agent yet. The chat of an agent shows its own setup.
  let setups: [Setup]
  /// The projects in which the owner can start an agent.
  let startableProjects: [Project]
  let outbox: ActionOutbox
  let handOver: HandOverModel
  /// `false` without a connection to the server and to Chasm.
  let canAct: Bool
  /// The open chat in the iPad sidebar. `nil` on iPhone, where the list and a chat are never on the
  /// screen together.
  let selection: Binding<AgentID?>?
  let onOpen: (AgentID) -> Void
  let onOpenSecondary: ((AgentID) -> Void)?
  let onDictate: (AgentID) -> Void
  let onOpenPreview: (PreviewTarget) -> Void
  let onOpenChanges: (AgentID) -> Void
  /// Opens the sheet **New agent** with this project.
  let onNewAgent: (ProjectID) -> Void

  @State private var openSetup: SetupID?
  @State private var openAutomation: AutomationRun?
  @State private var folded = FoldedProjects.shared
  @AppStorage("rekku.isAutomationsOpen") private var isAutomationsOpen = true
  // Not in `FoldedProjects`: this group is folded at first, and a project can have its name.
  @AppStorage("rekku.isSnoozedOpen") private var isSnoozedOpen = false
  @State private var renamedAgent: Agent?

  var body: some View {
    let selected = selection?.wrappedValue
    let actions = AgentListActions(
      outbox: outbox, handOver: handOver, canAct: canAct, onRename: { renamedAgent = $0 },
      onOpenPreview: onOpenPreview, onOpenChanges: onOpenChanges)
    let shownProjects = AgentProject.merge(
      agentProjects: projects, startable: startableProjects, setups: setups)
    let repeatedNames = shownProjects.map(\.name).repeated
    // A setup has only the name of its project. Of two projects with that name, the first gets it.
    let setupsByProject = Dictionary(grouping: setups) { setup in
      shownProjects.first { $0.name == setup.project }?.id
    }
    List(selection: selection) {
      AgentSummary(
        projects: projects, automations: automations, current: selected, onOpen: onOpen,
        onOpenAutomation: open)
      if !automations.isEmpty {
        ProjectRow(
          name: String(localized: "Automations"),
          symbolName: "bolt.circle",
          agentCount: automations.count,
          waitingCount: automations.count { $0.kind.isUrgent },
          isFolded: !isAutomationsOpen,
          countLabel: automations.count == 1
            ? String(localized: "1 run") : String(localized: "\(automations.count) runs"),
          onToggle: {
            withAnimation(.spring(duration: 0.25, bounce: 0)) { isAutomationsOpen.toggle() }
          }
        )
        .modifier(PlainListRow())
        .selectionDisabled()
        if isAutomationsOpen {
          ForEach(automations) { run in
            let isLast = run.id == automations.last?.id
            if let chat = run.chat {
              AutomationRow(
                run: run,
                part: isLast ? .bottom : .middle,
                isSelected: chat.agent == selected,
                onOpen: { open(run) },
                onOpenSecondary: onOpenSecondary
              )
              .tag(chat.agent)
            } else {
              AutomationRow(
                run: run,
                part: isLast ? .bottom : .middle,
                isSelected: false,
                onOpen: { open(run) },
                onOpenSecondary: nil
              )
              .selectionDisabled()
            }
          }
        }
      }
      ForEach(shownProjects) { project in
        let projectSetups = setupsByProject[project.id] ?? []
        let hasItems = !project.agents.isEmpty || !projectSetups.isEmpty
        let isFolded = hasItems && folded.contains(project)
        let startable = startableProjects.project(for: project.id)
        let profile = startable?.profile ?? project.agents.compactMap(\.profile).first
        let repeatedDetail =
          repeatedNames.contains(project.name) && !project.branchList.isEmpty
          ? project.branchList : nil
        ProjectRow(
          name: project.name,
          profile: profile,
          repeatedDetail: repeatedDetail,
          agentCount: project.agents.count,
          waitingCount: project.agents.count { $0.status == .waiting }
            + projectSetups.count { $0.state == .stopped },
          isFolded: isFolded,
          canStartAgent: canAct,
          onNewAgent: startable.map { target in { onNewAgent(target.project) } },
          onToggle: hasItems
            ? {
              withAnimation(.spring(duration: 0.25, bounce: 0)) {
                folded.toggle(project, in: shownProjects)
              }
            } : nil
        )
        .modifier(PlainListRow())
        .selectionDisabled()
        if !isFolded {
          ForEach(project.worktrees) { worktree in
            WorktreeRows(
              worktree: worktree, selected: selected, actions: actions, onOpen: onOpen,
              onOpenSecondary: onOpenSecondary, onDictate: onDictate)
          }
          ForEach(projectSetups) { setup in
            SetupRow(setup: setup) { openSetup = setup.setup }
              .selectionDisabled()
          }
        }
      }
      if !snoozed.isEmpty {
        ProjectRow(
          name: String(localized: "Snoozed"), symbolName: "moon.zzz", agentCount: snoozed.count,
          waitingCount: 0, isFolded: !isSnoozedOpen,
          onToggle: {
            withAnimation(.spring(duration: 0.25, bounce: 0)) { isSnoozedOpen.toggle() }
          }
        )
        .modifier(PlainListRow())
        .selectionDisabled()
        if isSnoozedOpen {
          ForEach(snoozed) { agent in
            SnoozedAgentRow(
              agent: agent, isSelected: agent.agent == selected, actions: actions, onOpen: onOpen,
              onOpenSecondary: onOpenSecondary
            )
            .tag(agent.agent)
          }
        }
      }
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .scrollContentBackground(.hidden)
    .renameAlert(agent: $renamedAgent, outbox: outbox)
    .sheet(item: openSetupItem(in: setups)) { setup in
      SetupScreen(setup: setup, outbox: outbox, canAct: canAct)
    }
    .sheet(item: $openAutomation) { run in
      AutomationDetailSheet(run: automations.first { $0.id == run.id } ?? run)
    }
    .overlay {
      if shownProjects.isEmpty, snoozed.isEmpty, automations.isEmpty {
        ContentUnavailableView {
          VStack(spacing: 10) {
            RekkuMark(lineWidth: 2.6)
              .frame(width: 52, height: 52)
              .foregroundStyle(Theme.accent)
            Text("All quiet")
          }
        } description: {
          Text("The Claude Code and Antigravity agents of Chasm show up here.")
        }
      }
    }
  }

  /// The sheet closes when the setup ends or gets its agent.
  private func openSetupItem(in setups: [Setup]) -> Binding<Setup?> {
    Binding(
      get: { setups.first { $0.setup == openSetup } },
      set: { if $0 == nil { openSetup = nil } })
  }

  private func open(_ run: AutomationRun) {
    if let chat = run.chat {
      onOpen(chat.agent)
    } else {
      if let runID = run.run, !run.seen {
        outbox.markAutomationSeen(runID)
      }
      openAutomation = run
    }
  }
}

private struct ProjectRow: View {
  let name: String
  var profile: Profile? = nil
  /// Tells the project apart from another one with the same name.
  var repeatedDetail: String? = nil
  var symbolName: String? = nil
  let agentCount: Int
  let waitingCount: Int
  let isFolded: Bool
  var countLabel: String? = nil
  var canStartAgent = false
  var onNewAgent: (() -> Void)? = nil
  var onToggle: (() -> Void)? = nil

  var body: some View {
    let label = ProjectRowLabel(
      name: name,
      profile: profile,
      // Under an open project, the branches have their own rows.
      detail: isFolded ? repeatedDetail : nil,
      symbolName: symbolName,
      agentCount: agentCount,
      waitingCount: waitingCount,
      countLabel: countLabel,
      hasItems: onToggle != nil,
      isFolded: isFolded)
    HStack(spacing: 4) {
      if let onToggle {
        Button(action: onToggle) {
          label
        }
        // A list row runs all of its plain buttons with one tap. A borderless button runs alone.
        .buttonStyle(.borderless)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits([.isHeader, .isButton])
        .accessibilityValue(isFolded ? "Folded" : "Open")
      } else {
        label
          .accessibilityElement(children: .combine)
          .accessibilityAddTraits(.isHeader)
      }
      if let onNewAgent {
        let newAgentLabel: LocalizedStringKey =
          if let repeatedDetail {
            "New agent in \(name), \(repeatedDetail)"
          } else {
            "New agent in \(name)"
          }
        Button(action: onNewAgent) {
          Image(systemName: "plus")
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(Theme.muted)
            .opacity(canStartAgent ? 1 : 0.4)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.borderless)
        .disabled(!canStartAgent)
        .accessibilityLabel(newAgentLabel)
      }
    }
    .padding(.leading, 16)
    .padding(.trailing, onNewAgent == nil ? 16 : 6)
  }
}

private struct ProjectRowLabel: View {
  let name: String
  let profile: Profile?
  let detail: String?
  let symbolName: String?
  let agentCount: Int
  let waitingCount: Int
  let countLabel: String?
  let hasItems: Bool
  let isFolded: Bool

  var body: some View {
    HStack(spacing: 9) {
      Image(systemName: "chevron.down")
        .font(.caption2.weight(.bold))
        .foregroundStyle(Theme.faint)
        .rotationEffect(.degrees(isFolded ? -90 : 0))
        .opacity(hasItems ? 1 : 0)
        .frame(width: 12)
        .accessibilityHidden(true)
      if let symbolName {
        Image(systemName: symbolName)
          .font(.subheadline)
          .foregroundStyle(Theme.faint)
          .accessibilityHidden(true)
      }
      VStack(alignment: .leading, spacing: 1) {
        HStack(spacing: 6) {
          Text(name)
            .font(.headline)
            .foregroundStyle(Theme.strong)
          if let profile {
            ProfileBadge(profile: profile)
          }
        }
        if let detail, !detail.isEmpty {
          Text(verbatim: detail)
            .font(.footnote)
            .foregroundStyle(Theme.muted)
            .lineLimit(1)
        }
      }
      .multilineTextAlignment(.leading)
      .frame(maxWidth: .infinity, alignment: .leading)
      if isFolded {
        FoldedCounts(agentCount: agentCount, waitingCount: waitingCount, countLabel: countLabel)
      }
    }
    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
    .contentShape(.rect)
  }
}

private struct FoldedCounts: View {
  let agentCount: Int
  let waitingCount: Int
  let countLabel: String?

  var body: some View {
    // One line when it fits, else two.
    ViewThatFits(in: .horizontal) {
      HStack(spacing: 10) { counts }
      VStack(alignment: .trailing, spacing: 1) { counts }
    }
    .font(.footnote)
    .monospacedDigit()
  }

  @ViewBuilder private var counts: some View {
    if waitingCount > 0 {
      Text(waitingCount.needYouText)
        .foregroundStyle(Theme.waiting)
    }
    Text(countLabel ?? (agentCount == 1 ? "1 agent" : "\(agentCount) agents"))
      .foregroundStyle(Theme.faint)
  }
}

private struct WorktreeRows: View {
  let worktree: AgentWorktree
  let selected: AgentID?
  let actions: AgentListActions
  let onOpen: (AgentID) -> Void
  let onOpenSecondary: ((AgentID) -> Void)?
  let onDictate: (AgentID) -> Void

  var body: some View {
    let isFramed = selected != nil && worktree.agents.contains { $0.agent == selected }
    if let first = worktree.agents.first {
      BranchHeading(name: first.branchTitle, added: first.added, deleted: first.deleted)
        .modifier(AgentTreeRow(part: .top, isFramed: isFramed, minHeight: 32))
        .selectionDisabled()
    }
    ForEach(worktree.agents) { agent in
      let subagents = agent.subagents ?? []
      let isLast = agent.agent == worktree.agents.last?.agent
      AgentListRow(
        agent: agent, part: isLast && subagents.isEmpty ? .bottom : .middle, isFramed: isFramed,
        isSelected: agent.agent == selected, actions: actions, onOpen: onOpen,
        onOpenSecondary: onOpenSecondary, onDictate: onDictate
      )
      .tag(agent.agent)
      // The protocol gives a subagent no ID.
      ForEach(subagents.enumerated(), id: \.offset) { index, subagent in
        SubagentRow(subagent: subagent)
          .modifier(
            AgentTreeRow(
              part: isLast && index == subagents.count - 1 ? .bottom : .middle,
              isFramed: isFramed, minHeight: 32, isNested: true)
          )
          .selectionDisabled()
      }
    }
  }
}

private struct BranchHeading: View {
  let name: String
  let added: Int?
  let deleted: Int?

  var body: some View {
    HStack(spacing: 8) {
      Image(systemName: "arrow.triangle.branch")
        .imageScale(.small)
        .foregroundStyle(Theme.faint)
        .accessibilityHidden(true)
      Text(verbatim: name)
        .foregroundStyle(Theme.soft)
        .truncationMode(.middle)
      if let added {
        Text(verbatim: "+\(added)")
          .foregroundStyle(Theme.added)
          .layoutPriority(1)
          .accessibilityLabel("\(added) lines added")
      }
      if let deleted {
        Text(verbatim: "−\(deleted)")
          .foregroundStyle(Theme.removed)
          .layoutPriority(1)
          .accessibilityLabel("\(deleted) lines deleted")
      }
    }
    .font(.footnote.monospaced())
    .lineLimit(1)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
  }
}

private struct AgentListRow: View {
  let agent: Agent
  let part: WorktreeFramePart
  let isFramed: Bool
  let isSelected: Bool
  let actions: AgentListActions
  let onOpen: (AgentID) -> Void
  let onOpenSecondary: ((AgentID) -> Void)?
  let onDictate: (AgentID) -> Void

  @State private var snoozeChoices: [SnoozeChoice]?

  var body: some View {
    Button {
      onOpen(agent.agent)
    } label: {
      AgentRow(agent: agent, isSelected: isSelected)
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
    .modifier(AgentTreeRow(part: part, isFramed: isFramed, isSelected: isSelected))
    // The label of a swipe button is always white, so the accent colour is too light behind it.
    .swipeActions(edge: .leading, allowsFullSwipe: true) {
      Button("Dictate", systemImage: "mic.fill") { onDictate(agent.agent) }
        .tint(Theme.border)
    }
    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
      let canArchive = actions.canArchive(agent)
      Button("Archive", systemImage: "archivebox.fill") { actions.archive(agent) }
        // A disabled swipe button looks like an enabled one.
        .tint(canArchive ? Theme.archiveAction : Theme.raised)
        .disabled(!canArchive)
      Button("Snooze", systemImage: "moon.zzz.fill") {
        snoozeChoices = SnoozeChoice.choices(now: .now, calendar: .current)
      }
      .tint(Theme.snoozeAction)
      .disabled(!actions.canAct)
      if let onOpenSecondary {
        Button("Split", systemImage: "rectangle.split.2x1") { onOpenSecondary(agent.agent) }
          .tint(Theme.border)
      }
    }
    .contextMenu {
      AgentMenu(agent: agent, actions: actions, onOpenSecondary: onOpenSecondary)
    }
    .snoozeDialog(choices: $snoozeChoices, agent: agent, actions: actions)
  }
}
