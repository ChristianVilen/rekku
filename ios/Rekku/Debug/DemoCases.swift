#if DEBUG
  import Foundation
  import RekkuProtocol

  // Agents that each show one case of the chat screen. Everything here is invented.
  extension DemoMac {
    static let markdownAgent = AgentID(rawValue: "a-recipes")
    static let longCommandAgent = AgentID(rawValue: "a-photos")
    static let twoRequestsAgent = AgentID(rawValue: "a-units")
    static let choicesAgent = AgentID(rawValue: "a-widgets")
    static let queueAgent = AgentID(rawValue: "a-menu")
    /// Its requests come and go "on the Mac", see `playMacAnswers`.
    static let macAnswersAgent = AgentID(rawValue: "a-timer-sound")
    /// It asks for an approval under a long reply, see `playLateApproval`.
    static let lateApprovalAgent = AgentID(rawValue: "a-oven")
    static let imagesAgent = AgentID(rawValue: "a-drawings")
    /// It never got a prompt.
    static let emptyAgent = AgentID(rawValue: "a-empty")
    /// A usage limit without a reset time stopped it, and a prompt still waits. So it cannot be handed
    /// over.
    static let limitedQueueAgent = AgentID(rawValue: "a-spices")
    static let snoozedUntilAgent = AgentID(rawValue: "a-prices")
    static let snoozedUntilNeededAgent = AgentID(rawValue: "a-tomatoes")
    static let snoozedUntilWokenAgent = AgentID(rawValue: "a-compost")

    static func makeCaseAgents() -> [Agent] {
      let now = Int(Date.now.timeIntervalSince1970)
      func agent(
        _ id: AgentID, _ branch: String, _ status: AgentStatus, _ reason: AgentReason? = nil,
        minutes: Int, title: String, kind: AgentKind = .claude
      ) -> Agent {
        Agent(
          agent: id, project: "cookbook", worktree: branch, branch: branch, status: status,
          reason: reason, since: now - minutes * 60, title: title, kind: kind,
          model: kind == .agy ? "Gemini" : "Claude Opus")
      }
      return [
        agent(
          longCommandAgent, "photos", .waiting, .approval, minutes: 4,
          title: "Make all photos smaller"),
        agent(
          twoRequestsAgent, "units", .waiting, .approval, minutes: 7,
          title: "Show grams and ounces", kind: .agy),
        agent(
          choicesAgent, "widgets", .waiting, .question, minutes: 9, title: "Add home widgets"),
        agent(macAnswersAgent, "timer-sound", .working, minutes: 1, title: "Play a timer sound"),
        agent(lateApprovalAgent, "oven", .working, minutes: 8, title: "Compare the oven logs"),
        agent(queueAgent, "menu", .working, minutes: 5, title: "Plan the menu of a week"),
        agent(markdownAgent, "recipes", .idle, minutes: 1500, title: "Compare the recipes"),
        agent(
          imagesAgent, "drawings", .idle, minutes: 90, title: "Draw the recipe cards"),
        agent(emptyAgent, "empty", .idle, minutes: 3, title: "New chat"),
        Agent(
          agent: limitedQueueAgent, project: "cookbook", worktree: "spices", branch: "spices",
          status: .waiting, reason: .rateLimited, since: now - 2400, title: "Sort the spices",
          kind: .claude, model: "Claude Opus", usageLimit: UsageLimit(), stuckPrompts: 1),
        Agent(
          agent: snoozedUntilAgent, project: "cookbook", worktree: "prices", branch: "prices",
          status: .idle, since: now - 1800, title: "Show the price of each recipe", kind: .claude,
          snoozed: true, snoozedUntil: now + 5 * 3600),
        Agent(
          agent: snoozedUntilNeededAgent, project: "garden", worktree: "tomatoes",
          branch: "tomatoes", status: .idle, since: now - 7200, title: "Water the tomatoes less",
          kind: .agy, snoozed: true, previews: previews[snoozedUntilNeededAgent]),
        Agent(
          agent: snoozedUntilWokenAgent, project: "garden", worktree: "compost",
          branch: "compost", status: .idle, since: now - 9000, title: "Turn the compost",
          kind: .claude, snoozed: true, snoozedUntilWoken: true,
          draft: "Also remind me to add dry leaves."),
      ]
    }

    static func makeCaseChats() -> [Conversation] {
      [
        chat(
          markdownAgent,
          [
            (.prompt, "Compare the three bread recipes."), (.tool, "Read bread.json"),
            (.tool, "Searched for yeast"), (.tool, "Fetched https://example.com/bread"),
            (.tool, "Used timer · start 10 minutes"), (.tool, "Ran print-log --all"),
            (.reply, markdownSample),
          ]),
        chat(
          longCommandAgent,
          [
            (.prompt, "Make all photos smaller."),
            (.reply, "One command does it for all folders."),
          ],
          request: OpenRequest(
            request: RequestID(rawValue: "r-photos"), kind: .approval, title: "Run a command",
            sections: [
              DetailSection(title: "Command", format: .code, text: longCommand),
              DetailSection(
                title: "Also set", format: .code,
                text: "description: Make them \u{202E}smaller 👩‍💻\nrun_in_background: true"),
            ],
            always: "python3 tools/resize.py --quality 80 --folder *", takesReason: true)),
        chat(
          twoRequestsAgent,
          [
            (.prompt, "Show grams and ounces."),
            (.reply, "I change the format first. I also have a question."),
          ],
          requests: [
            OpenRequest(
              request: RequestID(rawValue: "r-units-edit"), kind: .approval, title: "Edit a file",
              sections: [
                DetailSection(
                  title: "Units.swift", format: .diff,
                  text: "-let unit = \"g\"\n+let unit = settings.unit\n+let digits = 1")
              ]),
            OpenRequest(
              request: RequestID(rawValue: "r-units-first"), kind: .question, title: "A question",
              questions: [
                Question(
                  question: "Which unit comes first?", header: "Order",
                  options: [
                    QuestionOption(label: "Grams", description: "For most of the world"),
                    QuestionOption(label: "Ounces"),
                  ])
              ]),
          ]),
        chat(
          choicesAgent,
          [(.prompt, "Add home widgets."), (.reply, "I can build three widgets.")],
          request: OpenRequest(
            request: RequestID(rawValue: "r-widgets"), kind: .question, title: "A question",
            questions: [
              Question(
                question: "Which widgets do you want?", header: "Widgets",
                options: [
                  QuestionOption(label: "Recipe of the day", description: "One photo and a name"),
                  QuestionOption(label: "Timers"),
                  QuestionOption(label: "Shopping list", description: "The next five things"),
                ], multiple: true, ownAnswer: true)
            ])),
        chat(
          queueAgent,
          [
            (.prompt, "Plan the menu of a week."),
            (.todos, "- [x] Read the recipes\n- [ ] Choose seven\n- [ ] Write the list"),
            (.reasoning, "The week needs **two** quick meals.\n\n- Monday\n- Thursday"),
          ],
          queued: [
            queued(11, "No fish on Friday.", .steer, .sending),
            queued(12, "Then write the shopping list for all seven days.", .queue, .queued),
            queued(16, "", .queue, .queued, images: [DemoImages.wide, DemoImages.tall]),
            queued(17, "Use these colours.", .queue, .queued, images: [DemoImages.wide]),
            queued(13, "Use what is left from Monday.", .steer, .unsure),
            queued(14, "Print the menu.", .queue, .failed),
            queued(
              15,
              String(
                repeating: "This is a long prompt that waits, with many wishes for the menu. ",
                count: 8), .queue, .queued),
          ], isWorking: true),
        chat(
          macAnswersAgent,
          [
            (.prompt, "Play a sound when a timer ends."),
            (.reply, "My requests come and go here, as if you answer them on the Mac."),
          ], isWorking: true),
        chat(
          lateApprovalAgent,
          (1...25).flatMap { number -> [(ItemKind, String)] in
            [
              (.prompt, "Look at the log of day \(number)."),
              (.reasoning, "Day \(number) has **two** peaks."),
              (.tool, "Read oven-\(number).log"),
              (.tool, "Ran python3 tools/peaks.py oven-\(number).log"),
              (
                .reply,
                "Day \(number) is fine. The oven needs \(number + 9) minutes to get hot, and it "
                  + "keeps its heat for the whole time.\n\n- The door was open two times.\n"
                  + "- The fan did not stop."
              ),
            ]
          } + [
            (.prompt, "Compare all days."), (.tool, "Read all.log"), (.reply, lateReply),
          ], isWorking: true),
        imagesChat(),
        chat(emptyAgent, []),
        chat(
          limitedQueueAgent,
          [(.prompt, "Sort the spices by name."), (.notice, "The limit is reached.")],
          queued: [queued(18, "Then by how old they are.", .queue, .queued)],
          queueNote: "not sent: the agent stopped", queueStuck: true),
        chat(
          snoozedUntilAgent,
          [(.prompt, "Show the price of each recipe."), (.reply, "I want to load the prices.")],
          request: OpenRequest(
            request: RequestID(rawValue: "r-prices"), kind: .approval, title: "Run a command",
            sections: [DetailSection(title: "Command", format: .code, text: "make prices")],
            takesReason: true)),
        chat(
          snoozedUntilNeededAgent,
          [(.prompt, "Water the tomatoes less."), (.reply, "They get 2 litres a day now.")]),
        chat(
          snoozedUntilWokenAgent,
          [
            (.notice, "Moved from main to compost with 2 uncommitted changes"),
            (.prompt, "Turn the compost each week."), (.reply, "I added it to the calendar."),
          ], noticeState: .complete),
      ]
    }

    /// Prompts with one image, with several, without text, with an image that the Mac lost, and with
    /// one that loads only at the second try.
    private static func imagesChat() -> Conversation {
      var conversation = chat(
        imagesAgent,
        [
          (.prompt, "Make the cards look like this."), (.reply, "I use the same colours."),
          (.prompt, ""), (.reply, "I see four drawings."),
          (.prompt, "And this one is long."), (.reply, "I use it as a line between two cards."),
          (.prompt, "This one is gone, and the next one loads at the second try."),
          (.prompt, ""), (.reply, "I have all that I need."),
        ])
      let images: [Int: [ChatImage]] = [
        0: [DemoImages.tall],
        2: [DemoImages.wide, DemoImages.tall, DemoImages.thin, DemoImages.wide],
        4: [DemoImages.thin],
        6: [DemoImages.lost],
        7: [DemoImages.unsteady],
      ]
      for (index, images) in images { conversation.items[index].images = images }
      return conversation
    }

    private static func queued(
      _ number: Int, _ text: String, _ mode: PromptMode, _ state: QueuedState,
      images: [ChatImage]? = nil
    ) -> QueuedPrompt {
      QueuedPrompt(
        prompt: ActionID(rawValue: "01DEMO000000000000000000\(number)"), text: text,
        images: images, mode: mode, state: state, editable: state == .queued)
    }

    /// The requests that `macAnswersAgent` shows, one after the other. Each one takes the place of
    /// the one before. `nil` is a time without a request.
    static func macAnswersRequest(step: Int) -> OpenRequest? {
      let id = RequestID(rawValue: "r-mac-\(step)")
      switch step % 4 {
      case 1:
        return OpenRequest(
          request: id, kind: .approval, title: "Run a command",
          sections: [DetailSection(title: "Command", format: .code, text: "play bell.wav")],
          always: "play *", takesReason: true)
      case 2:
        return OpenRequest(
          request: id, kind: .question, title: "A question",
          questions: [
            Question(
              question: "How loud must the sound be?",
              options: [QuestionOption(label: "Quiet"), QuestionOption(label: "Loud")],
              ownAnswer: true)
          ])
      case 3:
        return OpenRequest(
          request: id, kind: .question, title: "2 questions",
          questions: [
            Question(
              question: "Which sound?", header: "Sound",
              options: [QuestionOption(label: "Bell"), QuestionOption(label: "Bird")],
              ownAnswer: true),
            Question(
              question: "How many times?", header: "Times",
              options: [QuestionOption(label: "Once"), QuestionOption(label: "Three times")],
              ownAnswer: true),
          ])
      default:
        return nil
      }
    }

    static let lateCommand = "python3 tools/bake.py --program country-bread --heat 250"

    static func lateApproval(step: Int) -> OpenRequest {
      OpenRequest(
        request: RequestID(rawValue: "r-oven-\(step)"), kind: .approval, title: "Run a command",
        sections: [DetailSection(title: "Command", format: .code, text: lateCommand)],
        always: "python3 tools/bake.py *", takesReason: true)
    }

    /// Higher than the screen of an iPad together with the request.
    static let lateReply = """
      I read the logs of all days. The oven gets hot slowly in the morning, and the second half of \
      the month is better than the first one. The reason is the **new seal** of the door, see \
      `seal.md`.

      | Week | Time to 250 °C | Highest | Door |
      |:--|--:|--:|:--|
      | 1 | 14 min | 262 °C | Open two times, one time for four minutes |
      | 2 | 13 min | 259 °C | Open one time |
      | 3 | 11 min | 254 °C | Closed |
      | 4 | 10 min | 252 °C | Closed |

      ## What I would do

      1. **Start the oven earlier.** Ten minutes are not enough in the first week, and the bread \
      gets a pale crust when the stone is still cold.
      2. **Bake the country bread first.** It needs the highest heat, and the oven has it only at \
      the start.
      3. **Keep the door closed.** Each opening costs about 20 °C.
         - Use the light to look at the bread.
         - Turn the tray only one time.

      ## What is still open

      - The log of day 12 has a hole of three hours.
      - The fan makes a noise, but the heat is stable.
      - I do not know the weight of the stone.

      I start one program now, to see if the new times are right. It runs for about a minute.
      """

    private static let longCommand =
      "python3 tools/resize.py --quality 80 --folder photos/breakfast \\\n"
      + (1...40).map { "  --folder photos/course-\($0) --max-width 1200" }
      .joined(separator: " \\\n") + " \\\n  --delete-originals"

    /// Larger than the 256 KiB that the server sends.
    static let longLog =
      (1...6_000).map { "[\($0)] oven 180 °C, door closed, tray \($0 % 5)" }
      .joined(separator: "\n")

    static let codeAndTable = """
      ## The new code

      The chart takes its colours from here:

      ```swift
      struct ChartColors {
        let line = Color.orange // the temperature, one line for each day of the forecast
        let feelsLike = Color.orange.opacity(0.4)
      }
      ```

      | Screen | Labels | Fits |
      |:--|--:|:-:|
      | Small phone | 5 | yes |
      | Tablet | 14 | yes |
      """

    static let markdownSample = """
      # Three recipes

      All three work. The **second** is the *best* for a weekday, see \
      [the baking notes](https://example.com/notes) and `bread.json`.

      ## What is different

      1. **Country bread** needs a night.
         - 500 g flour
         - 350 g water
           - cold in summer
           - warm in winter
      2. **Pan bread** needs two hours.
      3. **Flat bread** needs no yeast.

      ### Still open

      - [x] Compare the flour
      - [ ] Test the oven
      - [ ] Write the shopping list

      > The dough is ready when it is twice as high.
      >
      > - Do not open the oven too early.

      ```swift
      func hydration(water: Double, flour: Double) -> Double {
        // The usual value is between 0.6 and 0.8, and a wetter dough gives larger holes in the bread.
        water / flour
      }
      ```

      | Bread | Time | Water |
      |:------|-----:|:-----:|
      | Country | 14 h | 70 % |
      | Pan | 2 h | 65 % |
      | Flat, with a long note about the pan that you need | 30 min | 55 % |

      ---

      Tell me which one you want.
      """
  }
#endif
