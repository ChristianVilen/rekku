import AppIntents
import RekkuProtocol
import SwiftUI
import WidgetKit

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
    // The system cuts off a lock-screen panel above 160 points. A header, 3 rows (or 2 rows with
    // the approval bar), and "+N more" fit up to this size.
    .dynamicTypeSize(...DynamicTypeSize.xLarge)
    .widgetURL(state.tapLink.url)
  }
}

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
      if !isStale, let awakeUntil {
        let now = Date.now
        if awakeUntil > now {
          PanelAwakeBadge(now: now, until: awakeUntil)
        }
      }
    }
  }
}

struct PanelAwakeBadge: View {
  let now: Date
  let until: Date

  /// Room for "23:59:59" in caption monospaced digits; live timer texts take all width offered.
  @ScaledMetric(relativeTo: .caption) private var timerWidth = 56.0

  var body: some View {
    HStack(spacing: 2) {
      Image(systemName: "cup.and.saucer.fill")
        .imageScale(.small)
        .accessibilityHidden(true)
      Text(timerInterval: now...until, countsDown: true)
        .monospacedDigit()
        .minimumScaleFactor(0.8)
        .multilineTextAlignment(.trailing)
        .frame(width: timerWidth, alignment: .trailing)
    }
    .font(.caption.weight(.medium))
    .foregroundStyle(Theme.accent)
    .lineLimit(1)
    .accessibilityElement(children: .combine)
    .accessibilityLabel(
      Text("Keeping Mac awake for \(Text(timerInterval: now...until, countsDown: true))"))
  }
}

struct PanelRowList: View {
  let rows: [PanelRow]
  let more: Int?

  var body: some View {
    let firstApprovalIndex = rows.firstIndex { $0.approval != nil }
    let visibleRows = Self.visibleRows(from: rows, firstApprovalIndex: firstApprovalIndex)
    let visibleApprovalIndex = firstApprovalIndex.map { min($0, 1) }
    let effectiveMore = more.map { $0 + (rows.count - visibleRows.count) } ?? 0
    let items = visibleRows.enumerated().map { index, row in
      PanelRowItem(
        id: row.agent.rawValue.isEmpty ? "row-\(index)" : row.agent.rawValue,
        index: index,
        row: row)
    }
    VStack(alignment: .leading, spacing: 2) {
      ForEach(items) { item in
        VStack(alignment: .leading, spacing: 6) {
          Link(destination: PanelLink(agent: item.row.agent).url) {
            PanelRowView(row: item.row)
          }
          if item.index == visibleApprovalIndex, let approval = item.row.approval {
            PanelApprovalBar(
              agent: item.row.agent,
              approval: approval,
              label: item.row.actionLabel,
              answer: item.row.answer)
          }
        }
      }
      if effectiveMore > 0 {
        Text("+\(effectiveMore) more")
          .font(.footnote)
          .foregroundStyle(Theme.muted)
      }
    }
  }

  private static func visibleRows(from rows: [PanelRow], firstApprovalIndex: Int?) -> [PanelRow] {
    guard let firstApprovalIndex, rows.count > 2 else { return rows }
    if firstApprovalIndex < 2 {
      return Array(rows.prefix(2))
    }
    return [rows[0], rows[firstApprovalIndex]]
  }
}

private struct PanelRowItem: Identifiable {
  let id: String
  let index: Int
  let row: PanelRow
}

struct PanelApprovalBar: View {
  let agent: AgentID
  let approval: PanelApproval
  let label: String
  let answer: PanelAnswer?

  var body: some View {
    HStack(spacing: 6) {
      Text(approval.summary)
        .font(.caption)
        .foregroundStyle(Theme.muted)
        .lineLimit(1)
        .privacySensitive()
      Spacer(minLength: 4)
      if let answer {
        Text(answer.label)
          .font(.caption.weight(.semibold))
          .foregroundStyle(answer.color)
          .fixedSize()
          .padding(.horizontal, 12)
          .padding(.vertical, 6)
          .background(Theme.background, in: .capsule)
          .overlay {
            Capsule()
              .strokeBorder(Theme.border, lineWidth: 1)
          }
      } else {
        Button(intent: DenyRequestIntent(agent: agent, request: approval.request, label: label)) {
          Text("Deny")
            .font(.caption.weight(.semibold))
            .foregroundStyle(Theme.failure)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(Theme.background, in: .capsule)
            .overlay {
              Capsule()
                .strokeBorder(Theme.border, lineWidth: 1)
            }
        }
        .buttonStyle(.plain)
        .contentShape(.capsule)
        .accessibilityLabel("Deny \(label)")
        Button(intent: ApproveRequestIntent(agent: agent, request: approval.request, label: label))
        {
          Text("Allow")
            .font(.caption.weight(.semibold))
            .foregroundStyle(Theme.onAccent)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(Theme.accent, in: .capsule)
        }
        .buttonStyle(.plain)
        .contentShape(.capsule)
        .accessibilityLabel("Allow \(label)")
      }
    }
  }
}

/// Omits the title because the lock screen is visible to others.
struct PanelRowView: View {
  let row: PanelRow

  /// One width for all symbols, so that the project names line up.
  @ScaledMetric(relativeTo: .subheadline) private var symbolWidth = 20.0
  /// Room for the widest time, "59 minutes".
  @ScaledMetric(relativeTo: .footnote) private var timeWidth = 72.0

  var body: some View {
    let visuals = row.panelVisuals
    HStack(alignment: .firstTextBaseline, spacing: 6) {
      HStack(alignment: .firstTextBaseline, spacing: 6) {
        Image(systemName: visuals.symbolName)
          .foregroundStyle(visuals.color)
          .frame(width: symbolWidth)
          .layoutPriority(2)
          .accessibilityLabel(visuals.accessibilityLabel)
        Text(row.project)
          .fontWeight(row.status == .waiting ? .semibold : .regular)
          .foregroundStyle(Theme.strong)
          .layoutPriority(1)
        if !row.branch.isEmpty {
          Text(row.branch)
            .foregroundStyle(Theme.muted)
        }
        if row.status == .waiting, let tag = visuals.tag {
          PanelStatusTag(text: tag, color: visuals.color)
            .layoutPriority(2)
        } else if row.status == .working, row.hasProgress {
          PanelProgressHint(added: row.added, deleted: row.deleted, subagents: row.subagents)
            .layoutPriority(2)
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      if let since = row.since {
        // Live time text takes all width offered and changes width each minute, so fix its width.
        Text(
          .currentDate,
          format: .agentRunTime(since: Date(timeIntervalSince1970: TimeInterval(since)))
        )
        .font(.footnote)
        .monospacedDigit()
        .minimumScaleFactor(0.85)
        .foregroundStyle(row.status == .waiting ? visuals.color : Theme.muted)
        .multilineTextAlignment(.trailing)
        .frame(width: timeWidth, alignment: .trailing)
        .layoutPriority(2)
      }
    }
    .font(.subheadline)
    .lineLimit(1)
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }
}

struct PanelStatusTag: View {
  let text: LocalizedStringResource
  let color: Color

  var body: some View {
    Text(text)
      .font(.caption2.weight(.semibold))
      .foregroundStyle(color)
      .padding(.horizontal, 5)
      .padding(.vertical, 1)
      .background(color.opacity(0.18), in: .capsule)
      .fixedSize()
  }
}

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

struct PanelCompactLeading: View {
  let waiting: Int
  let working: Int
  let done: Int

  var body: some View {
    let isDoneOnly = PanelState.isDoneOnly(waiting: waiting, working: working, done: done)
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

struct PanelCompactTrailing: View {
  let waiting: Int
  let working: Int
  let done: Int

  var body: some View {
    let isDoneOnly = PanelState.isDoneOnly(waiting: waiting, working: working, done: done)
    HStack(spacing: 4) {
      Image(systemName: isDoneOnly ? AgentStatus.done.symbolName : AgentStatus.working.symbolName)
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
        Image(systemName: AgentStatus.done.symbolName)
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

  /// `nil` without a summary, because the owner must see what a button allows. The server sends a
  /// summary only for the first row with a request.
  var approval: PanelApproval? {
    guard status == .waiting, !agent.rawValue.isEmpty,
      let request, !request.rawValue.isEmpty,
      let requestSummary, !requestSummary.isEmpty
    else { return nil }
    return PanelApproval(request: request, summary: requestSummary)
  }
}

struct PanelApproval {
  let request: RequestID
  let summary: String
}

extension PanelAnswer {
  var label: LocalizedStringResource {
    switch self {
    case .allowing: "Allowing…"
    case .denying: "Denying…"
    case .allowed: "Allowed"
    case .denied: "Denied"
    case .alreadyHandled: "Already handled"
    }
  }

  var color: Color {
    switch self {
    case .allowing, .allowed: Theme.accent
    case .denying, .denied, .alreadyHandled: Theme.muted
    }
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

  static func isDoneOnly(waiting: Int, working: Int, done: Int) -> Bool {
    waiting == 0 && working == 0 && done > 0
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
