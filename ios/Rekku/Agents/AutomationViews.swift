import RekkuProtocol
import SwiftUI

extension AutomationState {
  var isUrgent: Bool {
    self == .asks || self == .failed
  }

  var label: LocalizedStringKey {
    switch self {
    case .asks: "Needs you"
    case .failed: "Failed"
    case .changes: "Changes"
    case .finding: "Finding"
    case .working: "Running"
    case .unknown: "Automation"
    }
  }
}

struct AutomationStatusMark: View {
  let kind: AutomationState
  var size: CGFloat = 17

  @ScaledMetric(relativeTo: .body) private var scale = 1.0

  var body: some View {
    ZStack {
      switch kind {
      case .asks:
        StatusMark(status: .waiting, size: size)
      case .failed:
        Image(systemName: "xmark.circle.fill")
          .resizable()
          .symbolRenderingMode(.palette)
          .foregroundStyle(Theme.onAccent, Theme.failure)
          .fontWeight(.semibold)
      case .working:
        WorkingRing()
      case .changes:
        Image(systemName: "arrow.triangle.branch")
          .font(.system(size: size * scale * 0.78, weight: .semibold))
          .foregroundStyle(Theme.accent)
      case .finding:
        Image(systemName: "circle.fill")
          .font(.system(size: size * scale * 0.45))
          .foregroundStyle(Theme.accent)
      case .unknown:
        Image(systemName: "circle.fill")
          .font(.system(size: size * scale * 0.45))
          .foregroundStyle(Theme.muted)
      }
    }
    .frame(width: size * scale, height: size * scale)
    .accessibilityElement()
    .accessibilityLabel(kind.label)
  }
}

struct AutomationRow: View {
  let run: AutomationRun
  let part: WorktreeFramePart
  let isSelected: Bool
  let onOpen: () -> Void
  let onOpenSecondary: ((AgentID) -> Void)?

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    Button(action: onOpen) {
      AutomationRowContent(
        run: run, isSelected: isSelected, isLarge: dynamicTypeSize.isAccessibilitySize
      )
      .padding(.vertical, 4)
      .frame(maxWidth: .infinity, minHeight: 44)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
    .modifier(AgentTreeRow(part: part, isFramed: false, isSelected: isSelected))
    .contextMenu {
      if let chat = run.chat, let onOpenSecondary {
        Button("Open side by side", systemImage: "rectangle.split.2x1") {
          onOpenSecondary(chat.agent)
        }
      }
    }
  }
}

private struct AutomationRowContent: View {
  let run: AutomationRun
  let isSelected: Bool
  let isLarge: Bool

  private var isProminent: Bool {
    !run.seen || run.kind.isUrgent
  }

  private var summaryColor: Color {
    switch run.kind {
    case .asks: Theme.waiting
    case .failed: Theme.failure
    default: isSelected ? Theme.soft : Theme.muted
    }
  }

  private var ageColor: Color {
    switch run.kind {
    case .asks: Theme.waiting
    case .failed: Theme.failure
    default: isSelected ? Theme.soft : Theme.faint
    }
  }

  var body: some View {
    if isLarge {
      VStack(alignment: .leading, spacing: 6) {
        HStack(spacing: 10) {
          AutomationStatusMark(kind: run.kind)
          Spacer()
          if let at = run.atDate {
            AgeText(since: at)
              .foregroundStyle(ageColor)
          }
        }
        AutomationRowTitles(
          name: run.name, profile: run.profile, project: run.project, summary: run.summary,
          isProminent: isProminent, isSelected: isSelected, summaryColor: summaryColor,
          isLarge: true)
      }
      .accessibilityElement(children: .combine)
    } else {
      HStack(alignment: .center, spacing: 9) {
        AutomationStatusMark(kind: run.kind)
        AutomationRowTitles(
          name: run.name, profile: run.profile, project: run.project, summary: run.summary,
          isProminent: isProminent, isSelected: isSelected, summaryColor: summaryColor,
          isLarge: false)
        if let at = run.atDate {
          AgeText(since: at)
            .foregroundStyle(ageColor)
        }
      }
      .accessibilityElement(children: .combine)
    }
  }
}

private struct AutomationRowTitles: View {
  let name: String
  let profile: Profile?
  let project: String
  let summary: String
  let isProminent: Bool
  let isSelected: Bool
  let summaryColor: Color
  let isLarge: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 2) {
      if isLarge {
        Text(verbatim: name)
          .fontWeight(isProminent ? .semibold : .regular)
          .foregroundStyle(isProminent ? Theme.strong : Theme.text)
          .lineLimit(3)
        HStack(spacing: 6) {
          if let profile {
            ProfileBadge(profile: profile)
          }
          Text(verbatim: project)
            .font(.caption)
            .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
            .lineLimit(2)
        }
      } else {
        HStack(spacing: 6) {
          Text(verbatim: name)
            .fontWeight(isProminent ? .semibold : .regular)
            .foregroundStyle(isProminent ? Theme.strong : Theme.text)
            .lineLimit(1)
          if let profile {
            ProfileBadge(profile: profile)
          }
          Text(verbatim: project)
            .font(.caption)
            .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
            .lineLimit(1)
        }
      }
      if !summary.isEmpty {
        Text(verbatim: summary)
          .font(.footnote)
          .foregroundStyle(summaryColor)
          .lineLimit(2)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }
}

/// Full details for an automation run that has no chat.
struct AutomationDetailSheet: View {
  let run: AutomationRun

  @Environment(\.dismiss) private var dismiss

  var body: some View {
    NavigationStack {
      ScrollView {
        VStack(alignment: .leading, spacing: 14) {
          AutomationDetailHeader(name: run.name, project: run.project, profile: run.profile)
          AutomationDetailStatusRow(kind: run.kind, at: run.atDate)
          if !run.summary.isEmpty {
            AutomationDetailSummary(summary: run.summary, kind: run.kind)
          }
          if let detail = run.detail, !detail.isEmpty {
            AutomationDetailBody(detail: detail)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
      }
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text)
      .navigationTitle(run.name)
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
        if let detail = run.detail, !detail.isEmpty {
          ToolbarItem(placement: .primaryAction) {
            CopyButton(text: detail)
              .labelStyle(.iconOnly)
          }
        }
      }
    }
  }
}

private struct AutomationDetailHeader: View {
  let name: String
  let project: String
  let profile: Profile?

  var body: some View {
    VStack(alignment: .leading, spacing: 6) {
      Text(verbatim: name)
        .font(.title3.weight(.semibold))
        .foregroundStyle(Theme.strong)
      HStack(spacing: 8) {
        Text(verbatim: project)
          .font(.subheadline)
          .foregroundStyle(Theme.muted)
        if let profile {
          ProfileBadge(profile: profile)
        }
      }
    }
  }
}

private struct AutomationDetailStatusRow: View {
  let kind: AutomationState
  let at: Date?

  private var badgeColor: Color {
    switch kind {
    case .asks: Theme.waiting
    case .failed: Theme.failure
    case .working: Theme.working
    case .changes, .finding: Theme.accent
    case .unknown: Theme.muted
    }
  }

  var body: some View {
    HStack(spacing: 10) {
      HStack(spacing: 6) {
        AutomationStatusMark(kind: kind, size: 14)
          .accessibilityHidden(true)
        Text(kind.label)
          .font(.caption.weight(.semibold))
          .foregroundStyle(badgeColor)
      }
      .padding(.horizontal, 9)
      .padding(.vertical, 4)
      .background(badgeColor.opacity(0.16), in: .capsule)
      if let at {
        Text(at, format: .dateTime.month(.abbreviated).day().hour().minute())
          .font(.footnote)
          .foregroundStyle(Theme.muted)
      }
    }
  }
}

private struct AutomationDetailSummary: View {
  let summary: String
  let kind: AutomationState

  private var textColor: Color {
    switch kind {
    case .asks: Theme.waiting
    case .failed: Theme.failure
    default: Theme.text
    }
  }

  var body: some View {
    Text(verbatim: summary)
      .font(.body)
      .foregroundStyle(textColor)
      .textSelection(.enabled)
  }
}

private struct AutomationDetailBody: View {
  let detail: String

  var body: some View {
    Text(verbatim: detail)
      .font(.footnote.monospaced())
      .foregroundStyle(Theme.text)
      .textSelection(.enabled)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(12)
      .background(Theme.well, in: .rect(cornerRadius: 10))
      .overlay {
        RoundedRectangle(cornerRadius: 10)
          .strokeBorder(Theme.border, lineWidth: 1)
          .allowsHitTesting(false)
      }
  }
}
