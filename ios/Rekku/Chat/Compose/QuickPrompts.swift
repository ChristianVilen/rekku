import Observation
import RekkuProtocol
import SwiftUI

@MainActor
@Observable
final class QuickPromptStore {
  static let shared = QuickPromptStore()

  static let defaultPrompts = [
    "yes",
    "continue",
    "commit",
    "commit and push",
    "push the branch",
    "summarize what you did",
    "open a PR",
    "/compact",
    "/clear",
  ]

  private static let storageKey = "rekku.quickPrompts"

  var prompts: [String] {
    didSet {
      UserDefaults.standard.set(prompts, forKey: Self.storageKey)
    }
  }

  private init() {
    prompts =
      UserDefaults.standard.stringArray(forKey: Self.storageKey) ?? Self.defaultPrompts
  }

  func add(_ raw: String) {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, !prompts.contains(trimmed) else { return }
    prompts.append(trimmed)
  }

  func remove(atOffsets offsets: IndexSet) {
    prompts.remove(atOffsets: offsets)
  }

  func move(fromOffsets source: IndexSet, toOffset destination: Int) {
    prompts.move(fromOffsets: source, toOffset: destination)
  }

  func resetDefaults() {
    prompts = Self.defaultPrompts
  }
}

/// Picks the prompts that fit an agent's live state and program.
enum QuickPromptContext {
  /// Prompts worth sending right now, shown before the owner's saved prompts.
  static func suggestions(for agent: Agent) -> [String] {
    switch agent.status {
    case .waiting:
      return agent.reason == .turnFailed || agent.reason == .runLost ? ["continue"] : []
    case .done:
      if agent.uncommitted { return ["commit"] }
      return agent.commits != nil ? ["push the branch"] : []
    default:
      return []
    }
  }

  static func visiblePrompts(_ prompts: [String], kind: AgentKind) -> [String] {
    guard kind != .claude else { return prompts }
    // Slash commands and skills differ between agent programs.
    return prompts.filter { !$0.hasPrefix("/") }
  }
}

/// Floating horizontal bar of 1-tap quick-prompt chips. Show it only while no turn runs and no
/// request is open: otherwise a tap on `commit` could steer a running agent by accident.
struct QuickPromptsOverlay: View {
  let agent: Agent
  let isEnabled: Bool
  @Binding var showsQuickPrompts: Bool
  let onSend: (String) -> Void
  let onInsertDraft: (String) -> Void

  @State private var store = QuickPromptStore.shared
  @State private var sendTaps = 0
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    let suggested = QuickPromptContext.suggestions(for: agent)
    let rest = QuickPromptContext.visiblePrompts(store.prompts, kind: agent.kind)
      .filter { !suggested.contains($0) }
    ZStack {
      if showsQuickPrompts, !suggested.isEmpty || !rest.isEmpty {
        ScrollView(.horizontal, showsIndicators: false) {
          HStack(spacing: 8) {
            ForEach(Array(suggested.enumerated()), id: \.element) { index, prompt in
              StaggeredPromptChip(index: index) {
                promptChip(prompt, isSuggested: true)
              }
            }
            ForEach(Array(rest.enumerated()), id: \.element) { index, prompt in
              StaggeredPromptChip(index: suggested.count + index) {
                promptChip(prompt, isSuggested: false)
              }
            }
          }
          .padding(.horizontal, 2)
        }
        .padding(.vertical, 8)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .animation(.spring(duration: 0.2, bounce: 0), value: showsQuickPrompts)
    .animation(reduceMotion ? nil : .spring(duration: 0.2, bounce: 0), value: suggested)
    .sensoryFeedback(.impact(weight: .medium), trigger: sendTaps)
  }

  private func promptChip(_ prompt: String, isSuggested: Bool) -> some View {
    Button {
      sendTaps += 1
      showsQuickPrompts = false
      onSend(prompt)
    } label: {
      Text(prompt)
    }
    .buttonStyle(ComposeButtonStyle(look: isSuggested ? .selected : .plain))
    .accessibilityHint(isSuggested ? "Suggested now" : "")
    .disabled(!isEnabled)
    .contextMenu {
      Button("Insert into prompt", systemImage: "text.insert") {
        showsQuickPrompts = false
        onInsertDraft(prompt)
      }
    }
  }
}

private struct StaggeredPromptChip<Content: View>: View {
  let index: Int
  @ViewBuilder let content: () -> Content

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var isAppeared = false

  var body: some View {
    content()
      .opacity(isAppeared || reduceMotion ? 1 : 0)
      .offset(y: isAppeared || reduceMotion ? 0 : 7)
      .scaleEffect(isAppeared || reduceMotion ? 1 : 0.94)
      .onAppear {
        guard !reduceMotion else {
          isAppeared = true
          return
        }
        let delay = min(Double(index) * 0.025, 0.14)
        withAnimation(.spring(duration: 0.22, bounce: 0.05).delay(delay)) {
          isAppeared = true
        }
      }
  }
}

/// Settings editor for adding, removing, reordering, or resetting quick prompts.
struct QuickPromptsSettingsView: View {
  @State private var store = QuickPromptStore.shared
  @State private var newPrompt = ""

  var body: some View {
    Form {
      Group { sections }
        .themedRows()
    }
    .themedForm()
    .navigationTitle("Quick Prompts")
    .navigationBarTitleDisplayMode(.inline)
    .toolbar {
      ToolbarItem(placement: .topBarTrailing) {
        EditButton()
      }
    }
  }

  @ViewBuilder private var sections: some View {
    Section {
      HStack {
        TextField("New quick prompt", text: $newPrompt)
          .textInputAutocapitalization(.never)
          .submitLabel(.done)
          .onSubmit(addPrompt)
        Button("Add", action: addPrompt)
          .disabled(newPrompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
      }
    } header: {
      Text("Add prompt")
    } footer: {
      Text(
        "Tap the lightning button, or pull up on the prompt box, to send any of these in one tap. Long-press a chip to insert it into the prompt box instead. Suggested prompts for the agent's current state show first. On agents other than Claude Code, prompts that start with / are hidden."
      )
    }

    Section("Prompts") {
      ForEach(store.prompts, id: \.self) { prompt in
        Text(prompt)
      }
      .onDelete { store.remove(atOffsets: $0) }
      .onMove { store.move(fromOffsets: $0, toOffset: $1) }
    }

    Section {
      Button("Reset to defaults") {
        store.resetDefaults()
      }
    }
  }

  private func addPrompt() {
    store.add(newPrompt)
    newPrompt = ""
  }
}
