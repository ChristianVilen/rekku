#if DEBUG
  import Foundation
  import RekkuProtocol

  // All names, branches, and texts here are invented.
  extension DemoMac {
    static let workingAgent = AgentID(rawValue: "a-forecast")
    static let approvalAgent = AgentID(rawValue: "a-fix-login")
    static let questionAgent = AgentID(rawValue: "a-dark-mode")
    static let questionsAgent = AgentID(rawValue: "a-sync")
    static let unsupportedAgent = AgentID(rawValue: "a-export")
    static let laterWaitingAgent = AgentID(rawValue: "a-search")
    static let doneAgent = AgentID(rawValue: "a-icons")
    static let longChatAgent = AgentID(rawValue: "a-main")
    static let failedAgent = AgentID(rawValue: "a-tags")
    static let lostAgent = AgentID(rawValue: "a-backup")
    static let limitedAgent = AgentID(rawValue: "a-soil")
    static let signedOutAgent = AgentID(rawValue: "a-timer")
    static let unknownReasonAgent = AgentID(rawValue: "a-valve")
    /// The only agent of its project.
    static let onlyAgent = AgentID(rawValue: "a-blog")
    static let automationAsksAgent = AgentID(rawValue: "a-auto-deps")

    static func makeAgents() -> [Agent] {
      let now = Int(Date.now.timeIntervalSince1970)
      func agent(
        _ id: AgentID, _ project: String, _ branch: String, _ status: AgentStatus,
        _ reason: AgentReason? = nil, openRequest: String? = nil, minutes: Int, title: String?,
        kind: AgentKind = .claude, uncommitted: Bool = false, commits: Int? = nil,
        added: Int? = nil, deleted: Int? = nil, subagents: [Subagent]? = nil,
        usageLimit: UsageLimit? = nil, draft: String? = nil, stuckPrompts: Int? = nil
      ) -> Agent {
        Agent(
          agent: id, project: project, worktree: branch, branch: branch, status: status,
          reason: reason, openRequest: openRequest, since: now - minutes * 60, title: title,
          kind: kind, model: kind == .agy ? "Gemini" : "Claude Opus", uncommitted: uncommitted,
          commits: commits, main: branch == "main", added: added, deleted: deleted,
          subagents: subagents, previews: previews[id], usageLimit: usageLimit, draft: draft,
          stuckPrompts: stuckPrompts)
      }
      return [
        agent(
          workingAgent, "weather-app", "main", .working, minutes: 14,
          title: "Draw the forecast as a chart", uncommitted: true, added: 114, deleted: 31,
          subagents: [
            Subagent(title: "Check the old cache keys", since: now - 180),
            Subagent(title: "Compare the labels", since: now - 60),
          ]),
        agent(
          longChatAgent, "weather-app", "main", .idle, minutes: 190,
          title: "Questions about the code", uncommitted: true, added: 114, deleted: 31,
          usageLimit: UsageLimit(resetsAt: now + 90 * 60, continues: true)),
        agent(
          approvalAgent, "weather-app", "fix-login", .waiting, .approval,
          openRequest: "Run swift test --filter Login?", minutes: 2,
          title: "Fix the login that fails after a restart of the phone or an update of the app",
          uncommitted: true, commits: 3, added: 42, deleted: 8),
        agent(
          questionAgent, "weather-app", "dark-mode", .waiting, .question, minutes: 6,
          title: "Add a dark mode"),
        agent(
          doneAgent, "weather-app", "new-icons", .done, minutes: 21,
          title: "Replace the weather icons", commits: 1, added: 12),
        agent(
          questionsAgent, "notes-server", "offline-sync", .waiting, .question, minutes: 11,
          title: "Plan the offline sync", kind: .agy),
        agent(
          unsupportedAgent, "notes-server", "pdf-export", .waiting, .other, minutes: 25,
          title: "Export a note as a PDF"),
        agent(
          laterWaitingAgent, "notes-server", "search-index-with-a-long-branch-name", .working,
          minutes: 3, title: "Make the search faster", uncommitted: true, commits: 12,
          added: 2190, deleted: 333,
          subagents: [Subagent(title: "Compare 3 kinds of index", since: now - 90, approval: true)]
        ),
        agent(
          failedAgent, "notes-server", "tags", .waiting, .turnFailed, minutes: 40,
          title: "Add tags to notes", draft: "Try it again with a smaller number of notes.",
          stuckPrompts: 1),
        agent(
          lostAgent, "notes-server", "backup", .waiting, .runLost, minutes: 65,
          title: "Write a nightly backup", stuckPrompts: 2),
        agent(
          limitedAgent, "garden", "soil-sensor", .waiting, .rateLimited, minutes: 80,
          title: nil, kind: .agy,
          usageLimit: UsageLimit(resetsAt: now + 90 * 60, continues: false)),
        agent(
          signedOutAgent, "garden", "water-timer", .waiting, .signedOut, minutes: 100,
          title: "Set the water timer"),
        agent(
          unknownReasonAgent, "garden", "valve", .waiting, .unknown("newReason"), minutes: 120,
          title: "Open the valve from the phone"),
        agent(
          setupStoppedAgent, "garden", "harvest", .waiting, .setupStopped, minutes: 3, title: nil),
        agent(
          onlyAgent, "travel-blog", "main", .idle, minutes: 4000, title: "Sort the photos by day",
          draft: """
            Also make one folder for each trip.

            Put the photos without a date into a folder of their own, and tell me how many there are.
            """),
      ]
    }

    static func makeAutomations() -> [AutomationRun] {
      let now = Int(Date.now.timeIntervalSince1970)
      let asksChat = Agent(
        agent: automationAsksAgent, project: "weather-app",
        projectId: ProjectID(rawValue: "p-weather-app"), profile: workProfile,
        worktree: "auto-deps", branch: "chore/dependency-audit", status: .waiting,
        reason: .approval, openRequest: "Run swift package update?", since: now - 5 * 60,
        title: "Dependency audit", kind: .claude, model: "Claude Opus")
      return [
        AutomationRun(
          automation: AutomationID(rawValue: "auto-deps"),
          run: AutomationRunID(rawValue: "run-deps-1"),
          name: "Dependency audit", project: "weather-app",
          projectId: ProjectID(rawValue: "p-weather-app"), profile: workProfile,
          kind: .asks, summary: "Run swift package update?", at: now - 5 * 60, seen: false,
          chat: asksChat),
        AutomationRun(
          automation: AutomationID(rawValue: "auto-nightly"),
          run: AutomationRunID(rawValue: "run-nightly-1"),
          name: "Nightly build", project: "notes-server",
          projectId: ProjectID(rawValue: "p-notes-server"), profile: workProfile,
          kind: .failed, summary: "Exit code 1 during integration tests",
          detail: """
            $ go test -race ./internal/sync/...
            --- FAIL: TestOfflineConflictMerge (1.42s)
                merge_test.go:88: expected revision 4, got 3
                merge_test.go:91: missing tombstone for note "n-104"
            FAIL
            FAIL    notes-server/internal/sync    2.184s
            """,
          at: now - 42 * 60, seen: false),
        AutomationRun(
          automation: AutomationID(rawValue: "auto-links"),
          run: AutomationRunID(rawValue: "run-links-1"),
          name: "Broken link check", project: "travel-blog",
          projectId: ProjectID(rawValue: "p-travel-blog"), profile: personalProfile,
          kind: .finding, summary: "2 dead external links in posts/2026-04-oulu.md",
          detail: """
            Checked 48 external links across 12 posts.

            - posts/2026-04-oulu.md:19 — https://ferry.example.org/timetable (404 Not Found)
            - posts/2026-04-oulu.md:64 — https://museum.example.org/hours (503 Service Unavailable)
            """,
          at: now - 2 * 3600, seen: false),
      ]
    }

    static func makeCommands() -> [Command] {
      [
        Command(name: "commit", description: "Write a commit message and commit the changes"),
        Command(name: "review", description: "Look for mistakes in a change", arguments: "[pr]"),
        Command(name: "compact", description: "Make the chat shorter for the agent"),
        Command(name: "release-notes", description: "Write the release notes from the commits"),
        Command(name: "test", description: "Run the tests of one part", arguments: "<path>"),
        Command(name: "translate", description: "Translate the texts of the app"),
      ]
    }

    // MARK: - Turns

    static let longWork: [Step] = [
      .activity(.reasoning, "Thinking about the axis of the chart"),
      .activity(.tool, "Read ForecastChart.swift"),
      .reply(
        """
        The chart needs a **temperature axis** from −10 °C to 35 °C. I use `Chart` with one line \
        for each day – and a second, lighter line for the “feels like” value. Müller's formula \
        gives that value ☀️. Next I check that the labels do not overlap on a small phone.
        """),
      .activity(.tool, "Edited ForecastChart.swift"),
      .reply(codeAndTable),
      .reply("The labels fit now. I look at the next screen size."),
    ]

    static let workBeforeApproval: [Step] =
      (1...10).map { .activity(.tool, "Measured the search, run \($0) of 10") }
      + [
        .reply("The new index is **4 times** faster. I can build it for all notes now."),
        .ask(
          OpenRequest(
            request: RequestID(rawValue: "r-index"), kind: .approval,
            title: "Run a command",
            sections: [DetailSection(format: .code, text: "make index NOTES=all")],
            always: "make index", takesReason: true),
          .approval),
      ]

    static func answer(to prompt: String) -> [Step] {
      [
        .activity(.reasoning, "Reading your prompt"),
        .activity(.tool, "Searched the project"),
        .reply(
          """
          You wrote: “\(prompt.prefix(80))”. I looked at the code and made a small change. It \
          touches `one file` and the tests still pass ✅. Here is what I would do next: check \
          the result on a phone, then commit it.
          """),
      ]
    }

    // MARK: - Chats

    static func makeChats() -> [AgentID: Conversation] {
      var approvalChat = chat(
        approvalAgent,
        [
          (.prompt, "The login fails after I restart the app. Please fix it."),
          (.reasoning, "Looking for the place that stores the session"),
          (.tool, "Read SessionStore.swift"),
          (.tool, "Captured screenshot of LoginScreen"),
          (.reply, "The session is saved, but never read at the start. I want to run the tests."),
        ],
        request: OpenRequest(
          request: RequestID(rawValue: "r-tests"), kind: .approval, title: "Run a command",
          sections: [
            DetailSection(title: "Command", format: .code, text: "swift test --filter Login"),
            DetailSection(format: .markdown, text: "Runs the tests of the **login**."),
          ],
          always: "swift test", takesReason: true))
      approvalChat.items[3].images = [DemoImages.toolPreview]

      let automationAsksChat = chat(
        automationAsksAgent,
        [
          (.prompt, "Audit Swift package dependencies for security advisories."),
          (.tool, "Read Package.resolved"),
          (
            .reply,
            "Found one minor security update in `swift-nio` (2.78.0 → 2.78.2). I can update "
              + "`Package.resolved` and run the test suite."
          ),
        ],
        request: OpenRequest(
          request: RequestID(rawValue: "r-auto-deps"), kind: .approval, title: "Run a command",
          sections: [
            DetailSection(title: "Command", format: .code, text: "swift package update"),
            DetailSection(
              format: .markdown, text: "Updates `Package.resolved` to the patched versions."),
          ],
          always: "swift package update", takesReason: true))

      let chats = [
        approvalChat,
        automationAsksChat,
        chat(
          questionAgent,
          [
            (.prompt, "Add a dark mode."),
            (.reply, "I found 14 colours in the app. One question first."),
          ],
          request: OpenRequest(
            request: RequestID(rawValue: "r-theme"), kind: .question, title: "A question",
            questions: [
              Question(
                question: "How must the app choose the mode?", header: "Mode",
                options: [
                  QuestionOption(label: "Like the phone", description: "Follow the system"),
                  QuestionOption(label: "Always dark"),
                  QuestionOption(label: "A setting", description: "Three choices in Settings"),
                ], ownAnswer: true)
            ])),
        chat(
          questionsAgent,
          [
            (.prompt, "Make a plan for the offline sync."),
            (.plan, "1. Save the changes on the phone\n2. Send them later\n3. Solve conflicts"),
            (.reply, "I need some decisions before I start."),
          ],
          request: OpenRequest(
            request: RequestID(rawValue: "r-sync"), kind: .question, title: "3 questions",
            questions: [
              Question(
                question: "Which change wins in a conflict?", header: "Conflicts",
                options: [
                  QuestionOption(label: "The newest"),
                  QuestionOption(label: "Ask me", description: "Show both versions"),
                ]),
              Question(
                question: "What must work offline?", header: "Parts",
                options: [
                  QuestionOption(label: "Read"), QuestionOption(label: "Write"),
                  QuestionOption(label: "Search"),
                ], multiple: true),
              Question(
                question: "What is the name of the new setting?", header: "Name",
                options: [QuestionOption(label: "Offline mode")], ownAnswer: true),
            ])),
        chat(
          unsupportedAgent,
          [
            (.prompt, "Export a note as a PDF."),
            (.reply, "The tool asks for something that only the Mac can show."),
          ],
          request: OpenRequest(
            request: RequestID(rawValue: "r-form"), kind: .unsupported,
            title: "Fill in a form. Answer it on the Mac.")),
        chat(
          workingAgent,
          [
            (.prompt, "Draw the forecast as a chart."),
            (.todos, "- [x] Read the data\n- [ ] Draw the chart\n- [ ] Check small phones"),
          ],
          queued: [
            QueuedPrompt(
              prompt: ActionID(rawValue: "01DEMO00000000000000000001"),
              text: "After that, add the chance of rain as bars.", mode: .queue, state: .queued)
          ]),
        chat(
          laterWaitingAgent,
          [(.prompt, "Make the search faster."), (.subagent, "Compare 3 kinds of index")]),
        chat(
          doneAgent,
          [
            (.prompt, "Replace the weather icons."),
            (.tool, "Edited 12 files"),
            (.reply, "All icons are new. The commit is `Replace the weather icons`."),
          ], unread: true),
        chat(
          failedAgent,
          [
            (.prompt, "Add tags to notes."),
            (.notice, "The turn failed: the service did not answer."),
          ]),
        chat(
          lostAgent,
          [
            (.prompt, "Write a nightly backup."),
            (.notice, "The agent's program stopped. Send a prompt to start it again."),
          ],
          queued: [
            QueuedPrompt(
              prompt: ActionID(rawValue: "01DEMO00000000000000000002"),
              text: "Keep the last 7 backups.", mode: .steer, state: .unsure),
            QueuedPrompt(
              prompt: ActionID(rawValue: "01DEMO00000000000000000003"),
              text: "And write a log.", mode: .steer, state: .failed),
            QueuedPrompt(
              prompt: ActionID(rawValue: "01DEMO00000000000000000004"),
              text: "Then test a restore.", mode: .queue, state: .queued),
            QueuedPrompt(
              prompt: ActionID(rawValue: "01DEMO00000000000000000005"),
              text: "Tell me how large a backup is.", mode: .queue, state: .queued),
          ], queueNote: "not sent: the agent stopped", queueStuck: true),
        chat(
          limitedAgent,
          [
            (.prompt, "Read the soil sensor every hour."),
            (.notice, "The limit is reached. It starts again at 18:00."),
          ]),
        chat(
          signedOutAgent,
          [(.prompt, "Set the water timer."), (.notice, "Claude is signed out on the Mac.")]),
        chat(
          unknownReasonAgent,
          [
            (.prompt, "Open the valve from the phone."),
            (.unknown("hologram"), "An item of a kind that this app does not know"),
          ]),
        chat(setupStoppedAgent, []),
        chat(
          onlyAgent,
          [(.prompt, "Sort the photos by day."), (.reply, "All photos are in 12 folders now.")]),
        longChat(),
      ]
      return Dictionary(
        uniqueKeysWithValues: (chats + makeCaseChats()).map { ($0.state.agent, $0) })
    }

    static func chat(
      _ agent: AgentID, _ items: [(ItemKind, String)], request: OpenRequest? = nil,
      requests: [OpenRequest] = [], queued: [QueuedPrompt] = [], unread: Bool = false,
      isWorking: Bool = false, noticeState: ItemState = .failed, queueNote: String? = nil,
      queueStuck: Bool = false
    ) -> Conversation {
      let now = Int(Date.now.timeIntervalSince1970)
      let turn = TurnID(rawValue: "turn-\(agent.rawValue)")
      let requests = [request].compactMap(\.self) + requests
      let hasTurn = isWorking || !requests.isEmpty
      return Conversation(
        items: items.enumerated().map { index, item in
          ChatItem(
            id: ItemID(rawValue: "\(agent.rawValue)-\(index)"), pos: (index + 1) * 10,
            at: now - (items.count - index) * 60, kind: item.0,
            state: item.0 == .notice ? noticeState : .complete, text: item.1,
            detail: [.tool, .subagent].contains(item.0))
        },
        state: ChatState(
          agent: agent, turn: hasTurn ? turn : nil, turnSince: hasTurn ? now - 180 : nil,
          lastTurn: turn, unread: unread, requests: requests, queued: queued,
          queueNote: queueNote, queueStuck: queueStuck))
    }

    /// 300 items with all kinds and all states.
    private static func longChat() -> Conversation {
      let now = Int(Date.now.timeIntervalSince1970)
      let count = 300
      let items = (0..<count).map { index in
        let round = index / 10 + 1
        var item = ChatItem(
          id: ItemID(rawValue: "long-\(index)"), pos: (index + 1) * 10,
          at: now - (count - index) * 90, kind: .reply, state: .complete, text: "")
        switch index % 10 {
        case 0:
          item.kind = .prompt
          item.text = "Question \(round): how does part \(round) of the app work?"
          if round == 2 { item.text += "\nAnd what does the sensor of the lighthouse measure?" }
        case 1:
          item.kind = .reasoning
          item.text = "Part \(round) has **two** files. I look at the larger one first."
        case 2:
          item.kind = .tool
          item.text = "Read Part\(round).swift"
          item.detail = true
        case 3:
          item.kind = .tool
          item.state = .failed
          item.text = "Ran make part-\(round)"
          item.detail = true
        case 4:
          item.text = """
            Part \(round) has **two** steps:

            - It reads the weather from the `station`.
            - It shows the weather – also in °F, if the owner wants that.
            """
        case 5:
          item.kind = .todos
          item.text = "- [x] Read part \(round)\n- [ ] Explain part \(round)"
        case 6:
          item.kind = .subagent
          item.state = .interrupted
          item.text = "Look for the tests of part \(round)"
          item.detail = true
        case 7:
          item.kind = .plan
          item.text = "1. Explain part \(round)\n2. Write it down"
        case 8 where round.isMultiple(of: 3):
          item.kind = .prompt
          item.from = "forecast-chart"
          item.text = "Do you use the file Part\(round).swift now?"
        case 8:
          item.kind = .notice
          item.text = "The chat was made shorter"
        default:
          item.text = "This is the start of a long explanation of part \(round) …"
          item.cut = true
          item.detail = true
        }
        return item
      }
      return Conversation(
        items: items,
        state: ChatState(
          agent: longChatAgent, lastTurn: TurnID(rawValue: "turn-long"), requests: [],
          queued: []))
    }

    static func makeDetail(of item: ChatItem) -> [DetailSection] {
      switch item.kind {
      case .tool where item.text.contains("print-log"):
        [DetailSection(title: "Output", format: .code, text: longLog)]
      case .tool:
        [
          DetailSection(title: "Input", format: .code, text: item.text),
          DetailSection(
            title: "Change", format: .diff,
            text: "@@ -1,2 +1,2 @@\n let unit = \"C\"\n-let days = 5\n+let days = 7"),
          DetailSection(title: "Output", format: .unknown("table"), text: "ok | 0.4 s"),
        ]
      case .reasoning, .subagent:
        [DetailSection(format: .markdown, text: "The **full text** of “\(item.text)”.")]
      default:
        [
          DetailSection(
            format: .markdown,
            text: String(repeating: "\(item.text) This is the rest of the text. ", count: 12))
        ]
      }
    }
  }
#endif
