import RekkuProtocol
import SwiftUI

/// The title of a chat in the navigation bar: the chat title, and below it the program with its
/// model and effort, the status, and the place of the agent. A tap opens the settings of the agent.
struct ChatHeader: View {
  let agent: Agent
  let settings: AgentSettingsModel
  let onOpenSettings: () -> Void

  var body: some View {
    Button(action: onOpenSettings) {
      VStack(alignment: .leading, spacing: 2) {
        HStack(spacing: 5) {
          Text(agent.chatTitle)
            .font(.headline)
            .foregroundStyle(Theme.strong)
          Image(systemName: "chevron.down")
            .font(.caption2.weight(.bold))
            .foregroundStyle(Theme.muted)
            .accessibilityHidden(true)
        }
        .lineLimit(1)
        HStack(spacing: 6) {
          if settings.isBypassing { BypassMark() }
          let now = Date.now
          let dates =
            agent.status == .waiting && agent.reason == .rateLimited
            ? agent.usageLimitRefreshDates(now: now) : []
          if !dates.isEmpty {
            TimelineView(.explicit(dates)) { context in
              HeaderDetails(agent: agent, model: modelText, now: context.date)
            }
          } else {
            HeaderDetails(agent: agent, model: modelText, now: now)
          }
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    // A navigation bar does not grow with the text.
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
    .accessibilityHint("Opens the model, the effort, and the mode")
  }

  /// For example "Opus 5.6 · High".
  private var modelText: String? {
    let model = settings.model.now.map(settings.modelName) ?? agent.model
    let parts = [model, settings.effort.now.map(EffortName.text)].compactMap(\.self)
    return parts.isEmpty ? nil : parts.joined(separator: " · ")
  }
}

private struct BypassMark: View {
  var body: some View {
    Text("Bypass")
      .font(.caption2.weight(.bold))
      .foregroundStyle(Theme.onAccent)
      .padding(.horizontal, 6)
      .padding(.vertical, 1)
      .background(Theme.failure, in: .capsule)
      .fixedSize()
      .accessibilityLabel("Bypass permissions")
  }
}

private struct HeaderDetails: View {
  let agent: Agent
  let model: String?
  let now: Date

  var body: some View {
    // On a narrow screen the project goes away first, then the profile badge, then the branch,
    // then the words of the status. The model and the mark of the status always stay.
    ViewThatFits(in: .horizontal) {
      HeaderLine(agent: agent, model: model, now: now, place: fullPlace, profile: agent.profile)
        .fixedSize()
      HeaderLine(
        agent: agent, model: model, now: now, place: agent.branchTitle, profile: agent.profile
      )
      .fixedSize()
      HeaderLine(agent: agent, model: model, now: now, place: agent.branchTitle)
        .fixedSize()
      HeaderLine(agent: agent, model: model, now: now, place: agent.branchTitle, cutsPlace: true)
      HeaderLine(agent: agent, model: model, now: now)
        .fixedSize()
      HeaderLine(agent: agent, model: model, now: now, hasStatusText: false)
    }
    .font(.caption)
    .foregroundStyle(Theme.muted)
    .lineLimit(1)
  }

  private var fullPlace: String {
    agent.project == agent.branchTitle
      ? agent.project : "\(agent.project) › \(agent.branchTitle)"
  }
}

private struct HeaderLine: View {
  let agent: Agent
  let model: String?
  let now: Date
  var place: String? = nil
  var profile: Profile? = nil
  /// `true` when the place takes only the space that is left.
  var cutsPlace = false
  var hasStatusText = true

  @ScaledMetric(relativeTo: .caption) private var cutPlaceWidth = 64.0

  var body: some View {
    HStack(spacing: 6) {
      AgentKindMark(kind: agent.kind, size: 11)
      if let model {
        Text(verbatim: model)
          .foregroundStyle(Theme.soft)
          .truncationMode(.middle)
      }
      HStack(spacing: 5) {
        StatusMark(status: agent.status, reason: agent.reason, size: 11)
          .accessibilityLabel(statusText)
          .accessibilityHidden(hasStatusText)
        if hasStatusText {
          statusText
            .foregroundStyle(agent.status == .waiting ? Theme.waiting : Theme.muted)
        }
      }
      .fixedSize()
      if let place {
        Text(verbatim: place)
          .truncationMode(.middle)
          // `ViewThatFits` compares the ideal width.
          .frame(
            idealWidth: cutsPlace ? cutPlaceWidth : nil, maxWidth: cutsPlace ? .infinity : nil,
            alignment: .leading)
      }
      if let profile {
        ProfileBadge(profile: profile)
      }
    }
  }

  private var statusText: Text {
    agent.reasonText(now: now).map { Text($0) } ?? agent.status.label
  }
}
