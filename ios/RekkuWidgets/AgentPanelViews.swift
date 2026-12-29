import AppIntents
import RekkuProtocol
import SwiftUI
import WidgetKit

/// The panel on the lock screen: the counts, up to 3 agents, and "+N more".
struct AgentPanelLockScreenView: View {
  let state: PanelState
  let isStale: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      PanelHeader(summary: state.summary, awakeUntil: state.awakeUntilDate, isStale: isStale)
      if !state.rows.isEmpty || state.more > 0 {
        PanelRowList(rows: state.rows, more: state.more)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, 16)
    .padding(.vertical, 14)
    .foregroundStyle(Theme.strong)
    .panelStale(isStale)
    // The system cuts off a lock-screen panel above 160 points. A header, 3 rows, and "+N more"
    // fit up to this size.
    .dynamicTypeSize(...DynamicTypeSize.xLarge)
    .widgetURL(state.tapLink.url)
  }
}

/// The Rekku mark and the counts, or a warning when the server sent no update in time.
struct PanelHeader: View {
  let summary: String
  let awakeUntil: Date?
  let isStale: Bool

  var body: some View {
    HStack(spacing: 6) {
      RekkuMark(lineWidth: 1.6)
        .frame(width: 26, height: 26)
      Text(isStale ? "No contact with the Mac" : summary)
        .font(.subheadline.weight(.semibold))
        .lineLimit(1)
        .frame(maxWidth: .infinity, alignment: .leading)
      if !isStale, let awakeUntil, awakeUntil > Date.now {
        PanelAwakeBadge(until: awakeUntil)
      }
    }
  }
}

/// Compact keep-awake indicator and live countdown for the panel header.
struct PanelAwakeBadge: View {
  let until: Date

  /// Room for "1:59:59" in caption monospaced digits; live timer texts take all width offered.
  @ScaledMetric(relativeTo: .caption) private var timerWidth = 48.0

  var body: some View {
    let now = Date.now
    let end = max(now, until)
    HStack(spacing: 2) {
      Image(systemName: "cup.and.saucer.fill")
        .imageScale(.small)
        .accessibilityHidden(true)
      Text(timerInterval: now...end, countsDown: true)
        .monospacedDigit()
        .minimumScaleFactor(0.85)
        .multilineTextAlignment(.trailing)
        .frame(width: timerWidth, alignment: .trailing)
    }
    .font(.caption.weight(.medium))
    .foregroundStyle(Theme.accent)
    .lineLimit(1)
    .accessibilityElement(children: .combine)
    .accessibilityLabel(
      Text("Keeping Mac awake for \(Text(timerInterval: now...end, countsDown: true))"))
  }
}

struct PanelRowList: View {
  let rows: [PanelRow]
  let more: Int

  var body: some View {
    let firstApprovalIndex = rows.firstIndex { $0.status == .waiting && $0.request != nil }
    let items = rows.enumerated().map { index, row in
      PanelRowItem(
        id: row.agent.rawValue.isEmpty ? "row-\(index)" : row.agent.rawValue,
        index: index,
        row: row)
    }
    VStack(alignment: .leading, spacing: 2) {
      ForEach(items) { item in
        VStack(alignment: .leading, spacing: 4) {
          Link(destination: PanelLink(agent: item.row.agent).url) {
            PanelRowView(row: item.row)
          }
          if item.index == firstApprovalIndex, let request = item.row.request {
            PanelApprovalBar(
              agent: item.row.agent,
              request: request,
              label: item.row.actionLabel,
              summary: item.row.requestSummary)
          }
        }
      }
      if more > 0 {
        Text("+\(more) more")
          .font(.footnote)
          .foregroundStyle(Theme.muted)
      }
    }
  }
}

private struct PanelRowItem: Identifiable {
  let id: String
  let index: Int
  let row: PanelRow
}

struct PanelApprovalBar: View {
  let agent: AgentID
  let request: RequestID
  let label: String
  let summary: String?

  var body: some View {
    HStack(spacing: 6) {
      if let summary, !summary.isEmpty {
        Text(summary)
          .font(.caption)
          .foregroundStyle(Theme.muted)
          .lineLimit(1)
          .privacySensitive()
      }
      Spacer(minLength: 4)
      Button(intent: DenyRequestIntent(agent: agent, request: request, label: label)) {
        Text("Deny")
          .font(.caption.weight(.semibold))
          .foregroundStyle(Theme.failure)
          .padding(.horizontal, 10)
          .padding(.vertical, 4)
          .background(Theme.background, in: .capsule)
          .overlay {
            Capsule()
              .strokeBorder(Theme.border, lineWidth: 1)
          }
          .clipShape(.capsule)
      }
      .buttonStyle(.plain)
      Button(intent: ApproveRequestIntent(agent: agent, request: request, label: label)) {
        Text("Allow")
          .font(.caption.weight(.semibold))
          .foregroundStyle(Theme.onAccent)
          .padding(.horizontal, 10)
          .padding(.vertical, 4)
          .background(Theme.accent, in: .capsule)
          .clipShape(.capsule)
      }
      .buttonStyle(.plain)
    }
  }
}

/// One agent: status, project, branch, compact status or progress hint, and the time in this
/// status. It shows no title, because anybody can read the lock screen.
struct PanelRowView: View {
  let row: PanelRow

  /// One width for all symbols, so that the project names line up.
  @ScaledMetric(relativeTo: .subheadline) private var symbolWidth = 20.0
  /// Room for the widest time, "59 minutes".
  @ScaledMetric(relativeTo: .footnote) private var timeWidth = 72.0

  var body: some View {
    HStack(alignment: .firstTextBaseline, spacing: 6) {
      Image(systemName: row.panelSymbolName)
        .foregroundStyle(row.panelColor)
        .frame(width: symbolWidth)
        .accessibilityLabel(row.panelAccessibilityLabel)
      Text(row.project)
        .fontWeight(row.status == .waiting ? .semibold : .regular)
        .foregroundStyle(Theme.strong)
        .layoutPriority(1)
      Text(row.branch)
        .foregroundStyle(Theme.muted)
        .layoutPriority(1)
      if row.status == .waiting, let tag = row.panelTag {
        PanelStatusTag(text: tag, color: row.panelColor)
      } else if row.status == .working, row.hasProgress {
        PanelProgressHint(added: row.added, deleted: row.deleted, subagents: row.subagents)
      }
      if let since = row.since {
        // A live time text takes all the width that it gets, and it changes its width each
        // minute. So it gets a fixed minimum and the names get the rest.
        Text(
          .currentDate,
          format: .agentRunTime(since: Date(timeIntervalSince1970: TimeInterval(since)))
        )
        .font(.footnote)
        .monospacedDigit()
        .foregroundStyle(row.status == .waiting ? row.panelColor : Theme.muted)
        .multilineTextAlignment(.trailing)
        .frame(minWidth: timeWidth, maxWidth: .infinity, alignment: .trailing)
      }
    }
    .font(.subheadline)
    .lineLimit(1)
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }
}

/// Short non-private waiting tag shown inline in a panel row.
struct PanelStatusTag: View {
  let text: LocalizedStringResource
  let color: Color

  var body: some View {
    Text(text)
      .font(.caption2.weight(.semibold))
      .foregroundStyle(color)
      .padding(.horizontal, 5)
      .padding(.vertical, 1)
      .background(color.opacity(0.18), in: Capsule())
      .fixedSize()
  }
}

/// Compact diff counts and active subagent count for a working panel row.
struct PanelProgressHint: View {
  let added: Int?
  let deleted: Int?
  let subagents: Int?

  var body: some View {
    HStack(spacing: 4) {
      if let added, added > 0 {
        Text(verbatim: "+\(added)")
          .foregroundStyle(Theme.added)
          .accessibilityLabel("\(added) lines added")
      }
      if let deleted, deleted > 0 {
        Text(verbatim: "−\(deleted)")
          .foregroundStyle(Theme.removed)
          .accessibilityLabel("\(deleted) lines deleted")
      }
      if let subagents, subagents > 0 {
        HStack(spacing: 2) {
          Image(systemName: "square.stack.3d.up.fill")
            .accessibilityHidden(true)
          Text(subagents, format: .number)
        }
        .foregroundStyle(Theme.accent)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("^[\(subagents) subagent](inflect: true)")
      }
    }
    .font(.caption2.monospacedDigit())
    .fixedSize()
  }
}

/// Dynamic Island, compact leading: the mark and the waiting count, or only the mark during
/// post-finish cooldown.
struct PanelCompactLeading: View {
  let waiting: Int
  let working: Int
  let done: Int

  private var isDoneOnly: Bool {
    waiting == 0 && working == 0 && done > 0
  }

  var body: some View {
    HStack(spacing: 4) {
      RekkuMark(lineWidth: 1.5)
        .frame(width: 20, height: 20)
      if !isDoneOnly {
        Text(waiting, format: .number)
          .fontWeight(.semibold)
          .monospacedDigit()
          .foregroundStyle(waiting > 0 ? AgentStatus.waiting.color : Theme.muted)
      }
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(isDoneOnly ? PanelState.doneLabel(done) : PanelState.needYou(waiting))
  }
}

/// Dynamic Island, compact trailing: the working count, or the done count during post-finish
/// cooldown.
struct PanelCompactTrailing: View {
  let waiting: Int
  let working: Int
  let done: Int

  private var isDoneOnly: Bool {
    waiting == 0 && working == 0 && done > 0
  }

  var body: some View {
    HStack(spacing: 4) {
      Image(systemName: isDoneOnly ? "checkmark.circle.fill" : AgentStatus.working.symbolName)
        .foregroundStyle(isDoneOnly ? AgentStatus.done.color : AgentStatus.working.color)
      Text(isDoneOnly ? done : working, format: .number)
        .fontWeight(.semibold)
        .monospacedDigit()
        .foregroundStyle(isDoneOnly ? AgentStatus.done.color : Theme.strong)
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(isDoneOnly ? PanelState.doneLabel(done) : PanelState.working(working))
  }
}

/// Dynamic Island, minimal: the waiting count, else a working dot, else a done checkmark, else the
/// mark.
struct PanelMinimal: View {
  let waiting: Int
  let working: Int
  let done: Int
  let summary: String

  var body: some View {
    Group {
      if waiting > 0 {
        Text(waiting, format: .number)
          .fontWeight(.semibold)
          .monospacedDigit()
          .foregroundStyle(AgentStatus.waiting.color)
      } else if working > 0 {
        Circle()
          .fill(AgentStatus.working.color)
          .frame(width: 8, height: 8)
      } else if done > 0 {
        Image(systemName: "checkmark.circle.fill")
          .foregroundStyle(AgentStatus.done.color)
      } else {
        RekkuMark(lineWidth: 1.5)
          .frame(width: 20, height: 20)
      }
    }
    .accessibilityElement(children: .ignore)
    .accessibilityLabel(summary)
  }
}

extension View {
  /// Turns the panel grey when the server sent no update before the stale date.
  func panelStale(_ isStale: Bool) -> some View {
    grayscale(isStale ? 1 : 0)
      .opacity(isStale ? 0.6 : 1)
  }
}

extension PanelRow {
  var actionLabel: String {
    branch.isEmpty ? project : "\(project) · \(branch)"
  }
}

extension PanelState {
  /// For example "2 need you · 3 working · 1 done". A count of 0 is left out.
  var summary: String {
    var parts: [String] = []
    if waiting > 0 { parts.append(Self.needYou(waiting)) }
    if working > 0 { parts.append(Self.working(working)) }
    if done > 0 { parts.append(Self.doneLabel(done)) }
    return parts.isEmpty ? "No agents running" : parts.joined(separator: " · ")
  }

  /// Where a tap outside a row goes. The server puts the agent that has waited longest first; a
  /// chat-less row opens the list.
  var tapLink: PanelLink {
    if let first = rows.first, first.status == .waiting {
      return PanelLink(agent: first.agent)
    }
    return .agents
  }

  static func needYou(_ count: Int) -> String {
    "\(count) \(count == 1 ? "needs" : "need") you"
  }

  static func working(_ count: Int) -> String {
    "\(count) working"
  }

  static func doneLabel(_ count: Int) -> String {
    "\(count) done"
  }
}
