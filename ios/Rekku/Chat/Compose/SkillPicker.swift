import RekkuProtocol
import SwiftUI

/// Floating autocomplete card for the space above the compose box, shown whenever the owner types
/// `/...` there.
struct SkillSuggestionsOverlay: View {
  let draft: ChatDraft
  let skills: [Command]
  let canSend: Bool
  let isDictating: Bool
  /// Returns `false` when it does not take the text. Then the text stays in the draft.
  let onSend: (String) -> Bool

  @State private var recents = RecentSkillStore.shared
  @State private var matches: [Command] = []
  @State private var selectTaps = 0
  @State private var sendTaps = 0
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  private var activeToken: SlashQuery? {
    guard !isDictating, !skills.isEmpty else { return nil }
    return SlashQuery.activeToken(in: draft.typed)
  }

  var body: some View {
    let token = activeToken
    let isVisible = token != nil && !matches.isEmpty
    ZStack {
      if isVisible, let token {
        SkillSuggestionsCard(
          matches: matches,
          canSendNow: canSend,
          onSelect: { skill in
            selectTaps += 1
            recents.record(skill.name)
            draft.typed = token.replacing(in: draft.typed, with: skill.name)
          },
          onSendNow: { skill in
            guard onSend(token.replacing(in: draft.typed, with: skill.name)) else { return }
            sendTaps += 1
            recents.record(skill.name)
            draft.clearText()
          }
        )
        .padding(.bottom, 8)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity
              .combined(with: .scale(scale: 0.97, anchor: .bottom))
              .combined(with: .offset(y: 6))
        )
      }
    }
    .animation(.spring(duration: 0.2, bounce: 0), value: isVisible)
    .sensoryFeedback(.selection, trigger: selectTaps)
    .sensoryFeedback(.impact(weight: .medium), trigger: sendTaps)
    .onAppear { recomputeMatches() }
    .onChange(of: draft.typed) { _, _ in recomputeMatches() }
    .onChange(of: skills) { _, _ in recomputeMatches() }
    .onChange(of: isDictating) { _, _ in recomputeMatches() }
    .onChange(of: recents.recentNames) { _, _ in recomputeMatches() }
  }

  private func recomputeMatches() {
    guard let token = activeToken else {
      if !matches.isEmpty { matches = [] }
      return
    }
    let filtered = Array(
      SkillMatcher.filter(skills, query: token.query, recentNames: recents.recentNames).prefix(24))
    if filtered != matches {
      matches = filtered
    }
  }
}

private struct SkillSuggestionsCard: View {
  let matches: [Command]
  let canSendNow: Bool
  let onSelect: (Command) -> Void
  let onSendNow: (Command) -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      ViewThatFits(in: .vertical) {
        SkillSuggestionList(
          matches: matches, canSendNow: canSendNow, onSelect: onSelect, onSendNow: onSendNow)
        ScrollView {
          SkillSuggestionList(
            matches: matches, canSendNow: canSendNow, onSelect: onSelect, onSendNow: onSendNow)
        }
        .scrollBounceBehavior(.basedOnSize)
      }
      .frame(maxHeight: 220)
    }
    .clipShape(.rect(cornerRadius: 16))
    .floatingCard(cornerRadius: 16)
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
  }
}

private struct SkillSuggestionList: View {
  let matches: [Command]
  let canSendNow: Bool
  let onSelect: (Command) -> Void
  let onSendNow: (Command) -> Void

  var body: some View {
    LazyVStack(spacing: 0) {
      ForEach(matches) { skill in
        SkillRow(
          skill: skill,
          compact: true,
          canSendNow: canSendNow,
          onSelect: { onSelect(skill) },
          onSendNow: { onSendNow(skill) }
        )
        .padding(.leading, 14)
        .padding(.trailing, 8)
        if skill.id != matches.last?.id {
          Divider()
            .overlay(Theme.border)
            .padding(.leading, 14)
        }
      }
    }
  }
}

struct SkillPickerSheet: View {
  let skills: [Command]
  var canSendNow = false
  let onInsert: (Command) -> Void
  /// Returns `false` when it does not take the prompt. Then the sheet stays open.
  var onSendNow: ((Command) -> Bool)? = nil

  @Environment(\.dismiss) private var dismiss
  @State private var recents = RecentSkillStore.shared
  @State private var searchText = ""
  @State private var sections: [SkillSection] = []
  @State private var searchMatches: [Command] = []
  @State private var selectTaps = 0
  @State private var sendTaps = 0

  var body: some View {
    NavigationStack {
      SkillPickerList(
        isSearching: !searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
        sections: sections,
        searchMatches: searchMatches,
        canSendNow: canSendNow,
        onInsert: { skill in
          selectTaps += 1
          recents.record(skill.name)
          onInsert(skill)
          dismiss()
        },
        onSendNow: onSendNow.map { handler in
          { skill in
            guard handler(skill) else { return }
            sendTaps += 1
            recents.record(skill.name)
            dismiss()
          }
        }
      )
      .navigationTitle("Skills")
      .navigationBarTitleDisplayMode(.inline)
      .searchable(text: $searchText, prompt: "Filter skills and commands")
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Cancel") { dismiss() }
        }
      }
      .sensoryFeedback(.selection, trigger: selectTaps)
      .sensoryFeedback(.impact(weight: .medium), trigger: sendTaps)
      .onAppear { rebuildSections() }
      .onChange(of: skills) { _, _ in rebuildSections() }
      .onChange(of: recents.recentNames) { _, _ in rebuildSections() }
      .onChange(of: searchText) { _, _ in rebuildSearch() }
    }
    .presentationDetents([.medium, .large])
    .presentationDragIndicator(.visible)
  }

  private func rebuildSections() {
    sections = SkillMatcher.sections(for: skills, recentNames: recents.recentNames)
    rebuildSearch()
  }

  private func rebuildSearch() {
    let trimmed = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else {
      if !searchMatches.isEmpty { searchMatches = [] }
      return
    }
    searchMatches = SkillMatcher.filter(skills, query: trimmed, recentNames: recents.recentNames)
  }
}

private struct SkillPickerList: View {
  let isSearching: Bool
  let sections: [SkillSection]
  let searchMatches: [Command]
  let canSendNow: Bool
  let onInsert: (Command) -> Void
  let onSendNow: ((Command) -> Void)?

  var body: some View {
    List {
      if isSearching {
        if searchMatches.isEmpty {
          ContentUnavailableView.search
        } else {
          ForEach(searchMatches) { skill in
            SkillRow(
              skill: skill,
              compact: false,
              canSendNow: canSendNow,
              onSelect: { onInsert(skill) },
              onSendNow: onSendNow.map { handler in { handler(skill) } }
            )
          }
          .themedRows()
        }
      } else {
        ForEach(sections) { section in
          Section(section.title) {
            ForEach(section.skills) { skill in
              SkillRow(
                skill: skill,
                compact: false,
                canSendNow: canSendNow,
                onSelect: { onInsert(skill) },
                onSendNow: onSendNow.map { handler in { handler(skill) } }
              )
            }
          }
          .themedRows()
        }
      }
    }
    .listStyle(.insetGrouped)
    .themedForm()
  }
}

private struct SkillRow: View {
  let skill: Command
  let compact: Bool
  let canSendNow: Bool
  let onSelect: () -> Void
  let onSendNow: (() -> Void)?

  var body: some View {
    HStack(spacing: compact ? 8 : 10) {
      Button(action: onSelect) {
        VStack(alignment: .leading, spacing: compact ? 2 : 3) {
          HStack(spacing: 6) {
            Text(verbatim: "/\(skill.name)")
              .font(
                compact
                  ? .subheadline.monospaced().weight(.semibold)
                  : .body.monospaced().weight(.medium)
              )
              .foregroundStyle(Theme.strong)
              .lineLimit(1)
            if let arguments = skill.arguments {
              Text(verbatim: arguments)
                .font(compact ? .caption.monospaced() : .footnote.monospaced())
                .foregroundStyle(Theme.muted)
                .lineLimit(1)
            }
          }
          if let description = skill.description, !description.isEmpty {
            Text(description)
              .font(compact ? .caption : .footnote)
              .foregroundStyle(Theme.muted)
              .lineLimit(compact ? 1 : 2)
          }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, compact ? 8 : 0)
        .contentShape(.rect)
      }
      .buttonStyle(.plain)

      if let onSendNow {
        Button(action: onSendNow) {
          Image(systemName: "arrow.up.circle.fill")
            .font(.title3)
            .foregroundStyle(canSendNow ? Theme.accent : Theme.faint)
            .frame(minWidth: 36, minHeight: 36)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(!canSendNow)
        .accessibilityLabel(Text("Send /\(skill.name) now"))
      }
    }
  }
}

#if DEBUG
  #Preview("Slash autocomplete") {
    @Previewable @State var dictation = DictationController(draft: ChatDraft("/re"))
    VStack {
      Spacer()
      SkillSuggestionsOverlay(
        draft: dictation.draft,
        skills: DemoMac.makeCommands(),
        canSend: true,
        isDictating: false,
        onSend: { _ in true }
      )
      .padding(.horizontal, 12)
      ComposeBox(dictation: dictation, canSend: true, onSend: { _, _, _ in true })
        .padding(.horizontal, 12)
        .padding(.bottom, 8)
    }
  }

  #Preview("Skill picker sheet") {
    SkillPickerSheet(
      skills: DemoMac.makeCommands(),
      canSendNow: true,
      onInsert: { _ in },
      onSendNow: { _ in true }
    )
  }
#endif
