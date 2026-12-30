import RekkuProtocol
import SwiftUI

/// One agent in the list: status, program, chat title, why it waits, and the time in this status.
struct AgentRow: View {
  let agent: Agent
  /// `true` for the open chat on iPad. The row is then on a lighter background.
  var isSelected = false

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    // At accessibility text sizes the title goes under the marks, so that it keeps its width.
    if dynamicTypeSize.isAccessibilitySize {
      VStack(alignment: .leading, spacing: 6) {
        HStack(spacing: 10) {
          marks
          Spacer()
          time
        }
        titles
      }
      .accessibilityElement(children: .combine)
    } else {
      HStack(spacing: 9) {
        marks
        titles
        time
      }
      .accessibilityElement(children: .combine)
    }
  }

  @ViewBuilder private var marks: some View {
    StatusMark(status: agent.status, reason: agent.reason)
    AgentKindMark(kind: agent.kind)
  }

  private var titles: some View {
    VStack(alignment: .leading, spacing: 1) {
      Text(agent.chatTitle)
        .fontWeight(needsAttention ? .semibold : .regular)
        .foregroundStyle(titleColor)
        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
      AgentSubtitle(agent: agent, isSelected: isSelected)
      AgentUnsentLine(agent: agent, isSelected: isSelected)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  @ViewBuilder private var time: some View {
    if let since = agent.sinceDate {
      AgeText(since: since)
        .foregroundStyle(
          agent.status == .waiting ? Theme.waiting : isSelected ? Theme.soft : Theme.faint)
    }
  }

  private var needsAttention: Bool {
    agent.status == .waiting || agent.status == .done
  }

  private var titleColor: Color {
    if needsAttention { return Theme.strong }
    if agent.status == .working { return Theme.text }
    return isSelected ? Theme.soft : Theme.muted
  }
}

private struct AgentSubtitle: View {
  let agent: Agent
  let isSelected: Bool

  var body: some View {
    let now = Date.now
    let dates = agent.status == .working ? [] : agent.usageLimitRefreshDates(now: now)
    if !dates.isEmpty {
      TimelineView(.explicit(dates)) { context in
        subtitleText(now: context.date)
      }
    } else {
      subtitleText(now: now)
    }
  }

  @ViewBuilder
  private func subtitleText(now: Date) -> some View {
    if let reason = agent.reasonText(now: now) {
      Text(reason)
        .font(.footnote)
        .foregroundStyle(Theme.waiting)
        .lineLimit(2)
    } else if let limitText = agent.usageLimitRowText(now: now) {
      Text(limitText)
        .font(.footnote)
        .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
        .lineLimit(2)
    }
  }
}

/// The prompts that did not go out and the unsent text of the chat, together on one line.
struct AgentUnsentLine: View {
  let agent: Agent
  let isSelected: Bool

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    if let text {
      text
        .font(.footnote)
        .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
    }
  }

  private var text: Text? {
    let stuck = agent.stuckPromptsText.map { Text($0).foregroundStyle(Theme.waiting) }
    let draft = agent.draftPreview.map {
      Text("\(Text("Draft").fontWeight(.semibold)) \(Text(verbatim: $0))")
    }
    // One `Text`, so that the end of the draft is what gets cut.
    if let stuck, let draft { return Text("\(stuck) · \(draft)") }
    return stuck ?? draft
  }
}

/// A subagent that works now, under its agent.
struct SubagentRow: View {
  let subagent: Subagent

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    HStack(spacing: 8) {
      StatusMark(status: subagent.approval ? .waiting : .working, size: 12)
      Text(subagent.title)
        .foregroundStyle(Theme.muted)
        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
        .frame(maxWidth: .infinity, alignment: .leading)
      if let since = subagent.sinceDate {
        AgeText(since: since)
          .foregroundStyle(subagent.approval ? Theme.waiting : Theme.faint)
      }
    }
    .font(.subheadline)
    .accessibilityElement(children: .combine)
  }
}

struct AgeText: View {
  let since: Date

  var body: some View {
    Text(.currentDate, format: ShortAge(start: since))
      .accessibilityLabel(Text(.currentDate, format: .agentRunTime(since: since)))
      .font(.footnote)
      .monospacedDigit()
      .contentTransition(.numericText())
      .fixedSize()
  }
}

#if DEBUG
  #Preview("Agent statuses") {
    ScrollView {
      ForEach(DemoMac.makeAgents()) { agent in
        AgentRow(agent: agent)
      }
      .padding()
    }
    .background(Theme.panel)
  }
#endif
