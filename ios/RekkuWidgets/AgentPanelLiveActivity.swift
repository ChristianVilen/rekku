import ActivityKit
import RekkuProtocol
import SwiftUI
import WidgetKit

/// The Live Activity panel for all agents, on the lock screen and in the Dynamic Island. A tap on
/// a row opens that agent's chat. A tap on another part opens the agent that has waited longest,
/// or the agent list when no agent waits.
struct AgentPanelLiveActivity: Widget {
  var body: some WidgetConfiguration {
    ActivityConfiguration(for: AgentPanelAttributes.self) { context in
      AgentPanelLockScreenView(state: context.state, isStale: context.isStale)
        // The status colours are too light for the pale panel of a lock screen in light mode.
        .activityBackgroundTint(Theme.panel)
        .activitySystemActionForegroundColor(Theme.strong)
    } dynamicIsland: { context in
      DynamicIsland {
        // The expanded island is at most 160 points high, and its round corners cut off the ends
        // of the last row. So the rows keep away from the sides, the text size stops at Large,
        // `PanelRowList` caps rows at 2 when an approval bar is shown, and "+N more" is left out:
        // the counts in the header already show the other agents.
        DynamicIslandExpandedRegion(.center) {
          PanelHeader(
            summary: context.state.summary,
            awakeUntil: context.state.awakeUntilDate,
            isStale: context.isStale
          )
          .foregroundStyle(Theme.strong)
          .panelStale(context.isStale)
          .dynamicTypeSize(...DynamicTypeSize.large)
        }
        DynamicIslandExpandedRegion(.bottom) {
          PanelRowList(rows: context.state.rows, more: nil)
            .padding(.horizontal, 10)
            .foregroundStyle(Theme.strong)
            .panelStale(context.isStale)
            .dynamicTypeSize(...DynamicTypeSize.large)
        }
      } compactLeading: {
        PanelCompactLeading(
          waiting: context.state.waiting, working: context.state.working, done: context.state.done
        )
        .foregroundStyle(Theme.strong)
        .panelStale(context.isStale)
      } compactTrailing: {
        PanelCompactTrailing(
          waiting: context.state.waiting, working: context.state.working, done: context.state.done
        )
        .foregroundStyle(Theme.strong)
        .panelStale(context.isStale)
      } minimal: {
        PanelMinimal(
          waiting: context.state.waiting, working: context.state.working, done: context.state.done,
          summary: context.state.summary
        )
        .foregroundStyle(Theme.strong)
        .panelStale(context.isStale)
      }
      .widgetURL(context.state.tapLink.url)
    }
  }
}

#if DEBUG
  extension PanelState {
    private static func secondsAgo(_ seconds: Int) -> Int {
      Int(Date.now.timeIntervalSince1970) - seconds
    }

    private static func secondsFromNow(_ seconds: Int) -> Int {
      Int(Date.now.timeIntervalSince1970) + seconds
    }

    fileprivate static let oneWaiting = PanelState(
      waiting: 1, working: 0, done: 0,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a1"), project: "weather-app", branch: "fix-login",
          status: .waiting, reason: .approval, since: secondsAgo(4 * 60),
          request: RequestID(rawValue: "1:req-1"),
          requestSummary: "Bash: cargo test --workspace")
      ],
      more: 0)

    /// The second agent has no summary, so it must never get buttons, also not when the first one
    /// has its answer.
    fileprivate static func twoRequests(_ answer: PanelAnswer?) -> PanelState {
      PanelState(
        waiting: 2, working: 0, done: 0,
        rows: [
          PanelRow(
            agent: AgentID(rawValue: "a1"), project: "weather-app", branch: "fix-login",
            status: .waiting, reason: .approval, since: secondsAgo(4 * 60),
            request: RequestID(rawValue: "1:req-1"),
            requestSummary: "Bash: cargo test --workspace", answer: answer),
          PanelRow(
            agent: AgentID(rawValue: "a2"), project: "notes-server", branch: "migrate-db",
            status: .waiting, reason: .approval, since: secondsAgo(60),
            request: RequestID(rawValue: "2:req-1")),
        ],
        more: 0)
    }

    fileprivate static let threeRows = PanelState(
      waiting: 1, working: 3, done: 1,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a1"), project: "weather-app", branch: "fix-login",
          status: .waiting, reason: .approval, since: secondsAgo(4 * 60),
          request: RequestID(rawValue: "1:req-1"),
          requestSummary: "Bash: cargo test --workspace"),
        PanelRow(
          agent: AgentID(rawValue: "a2"), project: "weather-app", branch: "main",
          status: .working, since: secondsAgo(12 * 60), added: 42, deleted: 7, subagents: 2),
        PanelRow(
          agent: AgentID(rawValue: "a3"), project: "notes-server", branch: "search-index",
          status: .working, added: 18),
      ],
      more: 2, awakeUntil: secondsFromNow(90 * 60))

    fileprivate static let waitingReasons = PanelState(
      waiting: 3, working: 0, done: 0,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a7"), project: "weather-app", branch: "release",
          status: .waiting, reason: .turnFailed, since: secondsAgo(2 * 60)),
        PanelRow(
          agent: AgentID(rawValue: "a8"), project: "notes-server", branch: "migrate-db",
          status: .waiting, reason: .setupStopped, since: secondsAgo(7 * 60)),
        PanelRow(
          agent: AgentID(rawValue: "a9"), project: "garden", branch: "main",
          status: .waiting, reason: .signedOut, since: secondsAgo(15 * 60)),
      ],
      more: 0, awakeUntil: secondsFromNow(90 * 60))

    fileprivate static let automationWaiting = PanelState(
      waiting: 2, working: 1, done: 0,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a10"), project: "weather-app", branch: "nightly",
          status: .waiting, reason: .turnFailed, automation: true, since: secondsAgo(5 * 60)),
        PanelRow(
          agent: AgentID(rawValue: "a11"), project: "notes-server", branch: "deps",
          status: .waiting, reason: .approval, automation: true, since: secondsAgo(90)),
        PanelRow(
          agent: AgentID(rawValue: "a12"), project: "garden", branch: "refactor",
          status: .working, since: secondsAgo(3 * 60), added: 120, deleted: 34, subagents: 3),
      ],
      more: 0)

    fileprivate static let longNames = PanelState(
      waiting: 2, working: 1, done: 0,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a4"),
          project: "customer-portal-with-a-long-name",
          branch: "feature/very-long-branch-name-for-the-new-checkout-flow",
          status: .waiting, reason: .approval, since: secondsAgo(2 * 3600)),
        PanelRow(
          agent: AgentID(rawValue: "a5"), project: "garden",
          branch: "a-branch-name-that-is-much-too-long-for-one-line", status: .waiting,
          reason: .turnFailed, since: secondsAgo(30)),
        PanelRow(
          agent: AgentID(rawValue: "a6"),
          project: "a-project-name-that-is-much-too-long-for-one-line", branch: "main",
          status: .working, since: secondsAgo(26 * 3600), added: 1240, deleted: 88, subagents: 2),
      ],
      more: 0, awakeUntil: secondsFromNow(90 * 60))

    fileprivate static let workingOnly = PanelState(
      waiting: 0, working: 2, done: 0,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a2"), project: "weather-app", branch: "main",
          status: .working, since: secondsAgo(12 * 60), added: 64, deleted: 12, subagents: 2),
        PanelRow(
          agent: AgentID(rawValue: "a3"), project: "notes-server", branch: "search-index",
          status: .working, since: secondsAgo(3 * 60), added: 9),
      ],
      more: 0)

    fileprivate static let doneOnly = PanelState(
      waiting: 0, working: 0, done: 2,
      rows: [
        PanelRow(
          agent: AgentID(rawValue: "a13"), project: "weather-app", branch: "fix-login",
          status: .done, since: secondsAgo(45)),
        PanelRow(
          agent: AgentID(rawValue: "a14"), project: "notes-server", branch: "search-index",
          status: .done, since: secondsAgo(2 * 60)),
      ],
      more: 0)

    fileprivate static let noAgents = PanelState(
      waiting: 0, working: 0, done: 0, rows: [], more: 0)
  }

  #Preview("Lock screen, 1 row", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.oneWaiting
  }

  #Preview("Lock screen, answers", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.twoRequests(nil)
    PanelState.twoRequests(.allowing)
    PanelState.twoRequests(.allowed)
    PanelState.twoRequests(.denied)
    PanelState.twoRequests(.alreadyHandled)
  }

  // The preview macro cannot make the content stale, and a widget extension shows only widget
  // previews. To see the stale panel, choose Stale under "Activity View Context" in the canvas.
  #Preview("Lock screen, 3 rows", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.threeRows
  }

  #Preview("Lock screen, waiting reasons", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.waitingReasons
  }

  #Preview("Lock screen, automation", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.automationWaiting
  }

  #Preview("Lock screen, long names", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.longNames
  }

  #Preview("Lock screen, done only", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.doneOnly
  }

  #Preview("Lock screen, no agents", as: .content, using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.noAgents
  }

  #Preview("Island compact", as: .dynamicIsland(.compact), using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.threeRows
    PanelState.workingOnly
    PanelState.doneOnly
  }

  #Preview("Island minimal", as: .dynamicIsland(.minimal), using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.threeRows
    PanelState.workingOnly
    PanelState.doneOnly
    PanelState.noAgents
  }

  #Preview("Island expanded", as: .dynamicIsland(.expanded), using: AgentPanelAttributes()) {
    AgentPanelLiveActivity()
  } contentStates: {
    PanelState.threeRows
    PanelState.waitingReasons
    PanelState.longNames
  }
#endif
