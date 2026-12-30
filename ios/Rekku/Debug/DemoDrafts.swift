#if DEBUG
  import Foundation
  import RekkuProtocol

  /// The drafts of the "Mac", and its open edits of queued prompts.
  ///
  /// - Each agent has a draft. The one of "Draw the recipe cards" (`a-drawings`) has a text, an image,
  ///   and a file from the start.
  /// - "Plan the menu of a week" (`a-menu`) has queued prompts for an edit. The one about the colours
  ///   has an image and a file. While an edit is open, its prompt and those behind it do not go out.
  /// - The launch arguments `-demoMacDraftAfter`, `-demoConflict`, `-demoMacEdit`, and
  ///   `-demoPromptGoesAfter` change something "on the Mac", see `DemoServer.swift`.
  extension DemoMac {
    /// What the owner writes for one agent.
    struct Writing {
      var draft = Draft(rev: 1, text: "")
      var edit: QueuedEdit?
    }

    /// The IDs are hashes, as on the real server.
    private static let colours = DraftFile(
      file: FileID(rawValue: String(repeating: "c0", count: 32)), name: "colours.pdf")
    private static let cardSizes = DraftFile(
      file: FileID(rawValue: String(repeating: "5e", count: 32)),
      name: "Sizes of all recipe cards.numbers")

    static func makeWritings(options: Options) -> [AgentID: Writing] {
      var writings = [
        imagesAgent: Writing(
          draft: Draft(
            rev: 4, text: "Make the next card like this one.", images: [DemoImages.wide],
            files: [cardSizes]))
      ]
      if options.editsOnMac {
        writings[queueAgent] = Writing(
          edit: QueuedEdit(
            edit: ActionID(rawValue: "01DEMO000000000000000000E1"),
            prompt: ActionID(rawValue: "01DEMO00000000000000000012"), holds: true,
            draft: Draft(
              rev: 3,
              text: "Then write the shopping list for all seven days. Sort it by shop.")))
      }
      return writings
    }

    /// The protocol does not tell the files of a queued prompt.
    static func makePromptFiles() -> [ActionID: [DraftFile]] {
      [ActionID(rawValue: "01DEMO00000000000000000017"): [colours]]
    }

    func compose(of agent: AgentID) -> Compose {
      let writing = writings[agent] ?? Writing()
      return Compose(agent: agent, draft: writing.draft, edit: writing.edit)
    }

    /// The drafts in the agent list and in the chats are the same.
    func connectWritings() {
      for index in agents.indices {
        let agent = agents[index].agent
        if let text = agents[index].draft {
          writings[agent] = Writing(draft: Draft(rev: 1, text: text))
        } else {
          agents[index].draft = listedDraft(of: agent)
        }
      }
      for (agent, chat) in chats { chats[agent]?.state.queueNote = queueNote(of: chat.state) }
    }

    private func listedDraft(of agent: AgentID) -> String? {
      let text = compose(of: agent).draft?.text ?? ""
      return text.isEmpty ? nil : text
    }

    private func change(_ agent: AgentID, _ change: (inout Writing) -> Void) {
      change(&writings[agent, default: Writing()])
      if let state = chats[agent]?.state, state.queueNote != queueNote(of: state) {
        changeState(of: agent) { _ in }
      }
      send(.compose(compose(of: agent)), to: agent)
      if let index = agents.firstIndex(where: { $0.agent == agent }),
        agents[index].draft != listedDraft(of: agent)
      {
        agents[index].draft = listedDraft(of: agent)
        sendAgents()
      }
    }

    /// Why the queue waits. The reason of a stuck queue comes from the fixture.
    func queueNote(of state: ChatState) -> String? {
      if state.queueStuck { return state.queueNote }
      guard let first = state.queued.first(where: { $0.state == .queued }) else { return nil }
      if writings[state.agent]?.edit?.prompt == first.prompt { return "waits for your edit" }
      return state.turn == nil ? nil : "runs after this turn"
    }

    // MARK: - Messages

    func saveDraft(_ message: SaveDraft) throws(Refusal) {
      let agent = message.agent
      _ = try conversation(of: agent)
      let files = try files(message.files)
      if let id = message.edit {
        // The Mac keeps the text aside when the edit has ended. The answer has no revision then.
        guard let edit = writings[agent]?.edit, edit.edit == id else { return }
        try checkRevision(message.rev, of: edit.draft, in: agent, edit: id)
        savedRevisions[message.action] = message.rev + 1
        change(agent) {
          $0.edit?.draft = Draft(
            rev: message.rev + 1, text: message.text, images: message.images, files: files)
        }
      } else {
        let draft = compose(of: agent).draft ?? Draft(rev: 1, text: "")
        try checkRevision(message.rev, of: draft, in: agent, edit: nil)
        savedRevisions[message.action] = message.rev + 1
        change(agent) {
          $0.draft = Draft(
            rev: message.rev + 1, text: message.text, images: message.images, files: files)
        }
      }
    }

    func beginEdit(of prompt: QueuedPrompt, _ message: QueuedChange) throws(Refusal) {
      guard prompt.editable else {
        throw Refusal(code: .rejected, message: "This prompt cannot change any more.")
      }
      change(message.agent) {
        guard $0.edit?.prompt != prompt.prompt else { return }
        $0.edit = QueuedEdit(
          edit: message.action, prompt: prompt.prompt, holds: true,
          draft: Draft(
            rev: 1, text: prompt.text, images: prompt.images, files: promptFiles[prompt.prompt]))
      }
      guard let time = options.promptGoesAfter else { return }
      Task { [weak self] in
        try? await Task.sleep(for: time)
        guard let self, writings[message.agent]?.edit?.prompt == prompt.prompt else { return }
        deliver(prompt, to: message.agent)
      }
    }

    func finishEdit(_ message: FinishEdit) throws(Refusal) {
      let agent = message.agent
      let edit = try openEdit(message.edit, of: agent)
      try checkRevision(message.rev, of: edit.draft, in: agent, edit: message.edit)
      let files = try files(message.files)
      guard !message.text.isEmpty || message.images != nil || files != nil else {
        throw Refusal(code: .rejected, message: "A queued prompt cannot be empty.")
      }
      promptFiles[edit.prompt] = files
      changeState(of: agent) { state in
        guard let index = state.queued.firstIndex(where: { $0.prompt == edit.prompt }) else {
          return
        }
        state.queued[index].text = message.text
        state.queued[index].images = message.images
      }
      endEdit(of: agent)
    }

    func cancelEdit(_ message: CancelEdit) throws(Refusal) {
      _ = try openEdit(message.edit, of: message.agent)
      endEdit(of: message.agent)
    }

    private func endEdit(of agent: AgentID) {
      change(agent) { $0.edit = nil }
      // The queue waited for the edit.
      if chats[agent]?.state.turn == nil { startNextPrompt(of: agent) }
    }

    private func openEdit(_ id: ActionID, of agent: AgentID) throws(Refusal) -> QueuedEdit {
      guard let edit = writings[agent]?.edit, edit.edit == id else {
        throw Refusal(code: .outdated, message: "This edit has ended.")
      }
      return edit
    }

    func files(_ ids: [FileID]?) throws(Refusal) -> [DraftFile]? {
      guard let ids else { return nil }
      let files = ids.compactMap { id in [Self.colours, Self.cardSizes].first { $0.file == id } }
      guard files.count == ids.count else {
        throw Refusal(
          code: .outdated,
          message: """
            An attachment is not on the Mac any more. Take it out, or open the chat again.
            """)
      }
      return files
    }

    /// With `-demoConflict`, the text changes "on the Mac" just before the first save.
    private func checkRevision(
      _ rev: Int, of draft: Draft, in agent: AgentID, edit: ActionID?
    ) throws(Refusal) {
      if options.conflicts, macChanged.insert(edit?.rawValue ?? agent.rawValue).inserted {
        writeOnMac(in: agent, isEdit: edit != nil)
      } else if draft.rev == rev {
        return
      }
      throw Refusal(code: .draftConflict, message: "The text changed on the Mac.")
    }

    // MARK: - On the Mac

    /// With `-demoMacDraftAfter`, the draft of each chat changes one time after the chat opens.
    func chatDidOpen(_ agent: AgentID) {
      guard let time = options.macDraftAfter, macChanged.insert(agent.rawValue).inserted else {
        return
      }
      Task { [weak self] in
        try? await Task.sleep(for: time)
        self?.writeOnMac(in: agent, isEdit: false)
      }
    }

    private func writeOnMac(in agent: AgentID, isEdit: Bool) {
      func write(_ draft: inout Draft) {
        draft.rev += 1
        draft.text += draft.text.isEmpty ? "Written on the Mac." : " Changed on the Mac."
      }
      change(agent) {
        if isEdit, var edit = $0.edit {
          write(&edit.draft)
          $0.edit = edit
        } else {
          write(&$0.draft)
        }
      }
    }

    // MARK: - Queue

    /// Takes a prompt out of the queue. As in Chasm, its content goes before the draft.
    func remove(_ prompt: QueuedPrompt, from agent: AgentID) {
      changeState(of: agent) { $0.queued.removeAll { $0.prompt == prompt.prompt } }
      change(agent) {
        let draft = $0.draft
        let images = (prompt.images ?? []) + (draft.images ?? [])
        let files = (promptFiles[prompt.prompt] ?? []) + (draft.files ?? [])
        $0.draft = Draft(
          rev: draft.rev + 1,
          text: [prompt.text, draft.text].filter { !$0.isEmpty }.joined(separator: "\n"),
          images: images.isEmpty ? nil : images, files: files.isEmpty ? nil : files)
      }
    }

    /// The queued prompts that do not wait for an edit.
    func freePrompts(of agent: AgentID) -> ArraySlice<QueuedPrompt> {
      let queued = chats[agent]?.state.queued ?? []
      guard let edited = writings[agent]?.edit?.prompt else { return queued[...] }
      return queued.prefix { $0.prompt != edited }
    }

    /// An edit ends when its prompt leaves the queue.
    func endLostEdit(of agent: AgentID) {
      guard let edit = writings[agent]?.edit,
        chats[agent]?.state.queued.contains(where: { $0.prompt == edit.prompt }) != true
      else { return }
      change(agent) { $0.edit = nil }
    }
  }
#endif
