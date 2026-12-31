import Foundation
import RekkuProtocol
import Testing

/// The directory `protocol/fixtures/` at the repo root, found from this file.
let fixturesDirectory: URL = {
  var url = URL(filePath: #filePath)
  for _ in 0..<5 { url.deleteLastPathComponent() }
  return url.appending(path: "protocol/fixtures", directoryHint: .isDirectory)
}()

func loadFixture(_ name: String) throws -> Data {
  try Data(contentsOf: fixturesDirectory.appending(path: "\(name).json"))
}

func jsonValue(_ data: Data) throws -> NSObject {
  try #require(try JSONSerialization.jsonObject(with: data) as? NSObject)
}

struct Fixture: Sendable, CustomTestStringConvertible {
  let name: String
  let decode: @Sendable (Data) throws -> any Encodable

  var testDescription: String { name }

  init<T: Codable & Sendable>(_ name: String, _ type: T.Type) {
    self.name = name
    self.decode = { try JSONDecoder().decode(T.self, from: $0) }
  }

  static let all: [Fixture] = [
    Fixture("hello", ClientMessage.self),
    Fixture("open_chat", ClientMessage.self),
    Fixture("close_chat", ClientMessage.self),
    Fixture("load_older", ClientMessage.self),
    Fixture("open_item", ClientMessage.self),
    Fixture("prompt", ClientMessage.self),
    Fixture("prompt_queue", ClientMessage.self),
    Fixture("prompt_images", ClientMessage.self),
    Fixture("queued", ClientMessage.self),
    Fixture("queued_remove", ClientMessage.self),
    Fixture("queued_resend", ClientMessage.self),
    Fixture("queued_discard", ClientMessage.self),
    Fixture("approve", ClientMessage.self),
    Fixture("approve_always", ClientMessage.self),
    Fixture("deny", ClientMessage.self),
    Fixture("deny_reason", ClientMessage.self),
    Fixture("answer", ClientMessage.self),
    Fixture("interrupt", ClientMessage.self),
    Fixture("mark_seen", ClientMessage.self),
    Fixture("mark_automation_seen", ClientMessage.self),
    Fixture("snooze", ClientMessage.self),
    Fixture("snooze_until_needed", ClientMessage.self),
    Fixture("wake", ClientMessage.self),
    Fixture("archive", ClientMessage.self),
    Fixture("unarchive", ClientMessage.self),
    Fixture("rename", ClientMessage.self),
    Fixture("set_model", ClientMessage.self),
    Fixture("set_effort", ClientMessage.self),
    Fixture("set_mode", ClientMessage.self),
    Fixture("stop_task", ClientMessage.self),
    Fixture("load_models", ClientMessage.self),
    Fixture("new_agent", ClientMessage.self),
    Fixture("new_agent_model", ClientMessage.self),
    Fixture("new_agent_images", ClientMessage.self),
    Fixture("new_agent_main", ClientMessage.self),
    Fixture("setup", ClientMessage.self),
    Fixture("setup_skip", ClientMessage.self),
    Fixture("setup_stop", ClientMessage.self),
    Fixture("setup_dismiss", ClientMessage.self),
    Fixture("open_preview", ClientMessage.self),
    Fixture("load_changes", ClientMessage.self),
    Fixture("load_changes_turn", ClientMessage.self),
    Fixture("load_diff", ClientMessage.self),
    Fixture("load_diff_turn", ClientMessage.self),
    Fixture("set_awake", ClientMessage.self),
    Fixture("push_config", ClientMessage.self),
    Fixture("push_config_no_token", ClientMessage.self),
    Fixture("app_state", ClientMessage.self),
    Fixture("app_state_closed", ClientMessage.self),
    Fixture("live_activity_config", ClientMessage.self),
    Fixture("live_activity_config_no_token", ClientMessage.self),
    Fixture("prompt_files", ClientMessage.self),
    Fixture("queued_edit", ClientMessage.self),
    Fixture("save_draft", ClientMessage.self),
    Fixture("save_draft_edit", ClientMessage.self),
    Fixture("finish_edit", ClientMessage.self),
    Fixture("cancel_edit", ClientMessage.self),
    Fixture("welcome", ServerMessage.self),
    Fixture("chasm", ServerMessage.self),
    Fixture("chasm_connecting", ServerMessage.self),
    Fixture("chasm_outdated", ServerMessage.self),
    Fixture("agents", ServerMessage.self),
    Fixture("agents_empty", ServerMessage.self),
    Fixture("projects", ServerMessage.self),
    Fixture("projects_empty", ServerMessage.self),
    Fixture("automations", ServerMessage.self),
    Fixture("automations_empty", ServerMessage.self),
    Fixture("setups", ServerMessage.self),
    Fixture("setups_empty", ServerMessage.self),
    Fixture("usage", ServerMessage.self),
    Fixture("usage_empty", ServerMessage.self),
    Fixture("chat", ServerMessage.self),
    Fixture("chat_older", ServerMessage.self),
    Fixture("chat_older_empty", ServerMessage.self),
    Fixture("chat_update", ServerMessage.self),
    Fixture("chat_update_removed", ServerMessage.self),
    Fixture("chat_update_images", ServerMessage.self),
    Fixture("chat_tool_images", ServerMessage.self),
    Fixture("chat_text", ServerMessage.self),
    Fixture("item_detail", ServerMessage.self),
    Fixture("item_detail_cut", ServerMessage.self),
    Fixture("chat_state", ServerMessage.self),
    Fixture("chat_state_question", ServerMessage.self),
    Fixture("chat_state_unsupported", ServerMessage.self),
    Fixture("chat_state_idle", ServerMessage.self),
    Fixture("chat_state_tasks", ServerMessage.self),
    Fixture("settings", ServerMessage.self),
    Fixture("settings_agy", ServerMessage.self),
    Fixture("models", ServerMessage.self),
    Fixture("models_empty", ServerMessage.self),
    Fixture("commands", ServerMessage.self),
    Fixture("commands_empty", ServerMessage.self),
    Fixture("preview", ServerMessage.self),
    Fixture("changes", ServerMessage.self),
    Fixture("changes_unavailable", ServerMessage.self),
    Fixture("diff", ServerMessage.self),
    Fixture("diff_binary", ServerMessage.self),
    Fixture("awake", ServerMessage.self),
    Fixture("awake_off", ServerMessage.self),
    Fixture("ok", ServerMessage.self),
    Fixture("error", ServerMessage.self),
    Fixture("error_chasm_unavailable", ServerMessage.self),
    Fixture("error_no_request", ServerMessage.self),
    Fixture("error_draft_conflict", ServerMessage.self),
    Fixture("ok_rev", ServerMessage.self),
    Fixture("chat_state_queue", ServerMessage.self),
    Fixture("compose", ServerMessage.self),
    Fixture("compose_empty", ServerMessage.self),
    Fixture("search", ClientMessage.self),
    Fixture("search_latest", ClientMessage.self),
    Fixture("load_history", ClientMessage.self),
    Fixture("load_history_until", ClientMessage.self),
    Fixture("load_prompts", ClientMessage.self),
    Fixture("load_prompts_before", ClientMessage.self),
    Fixture("find_message", ClientMessage.self),
    Fixture("load_older_until", ClientMessage.self),
    Fixture("restore_chat", ClientMessage.self),
    Fixture("continue_chat", ClientMessage.self),
    Fixture("hand_over", ClientMessage.self),
    Fixture("welcome_features", ServerMessage.self),
    Fixture("search_results", ServerMessage.self),
    Fixture("search_results_empty", ServerMessage.self),
    Fixture("history", ServerMessage.self),
    Fixture("prompts", ServerMessage.self),
    Fixture("prompts_empty", ServerMessage.self),
    Fixture("found", ServerMessage.self),
    Fixture("ok_agent", ServerMessage.self),
    Fixture("error_unknown_chat", ServerMessage.self),
    Fixture("error_unknown_item", ServerMessage.self),
    Fixture("pair_request", PairRequest.self),
    Fixture("pair_response", PairResponse.self),
    Fixture("pair_error", PairError.self),
    Fixture("image", ChatImage.self),
    Fixture("image_error", ImageError.self),
    Fixture("panel_state", PanelState.self),
  ]
}

@Suite struct FixtureTests {
  @Test(arguments: Fixture.all)
  func `Fixture survives a round trip`(fixture: Fixture) throws {
    let original = try loadFixture(fixture.name)
    let value = try fixture.decode(original)
    #expect(try jsonValue(JSONEncoder().encode(value)) == jsonValue(original))
    // An unknown value survives the round trip, but the app would not understand it.
    #expect(!String(reflecting: value).contains("unknown("))
  }

  @Test func `Every fixture file has a test case`() throws {
    let files = try FileManager.default.contentsOfDirectory(atPath: fixturesDirectory.path())
    let names = Set(files.filter { $0.hasSuffix(".json") }.map { String($0.dropLast(5)) })
    #expect(names == Set(Fixture.all.map(\.name)))
  }

  @Test func `Fixtures have the protocol version of the package`() throws {
    let decoder = JSONDecoder()
    let hello = try decoder.decode(Hello.self, from: loadFixture("hello"))
    #expect(hello.protocolVersion == RekkuProtocol.version)
    let welcome = try decoder.decode(Welcome.self, from: loadFixture("welcome"))
    #expect(welcome.protocolVersion == RekkuProtocol.version)
  }

  /// The app reacts to these codes. The Go tests compare the same fixtures with the constants of
  /// the server.
  @Test(arguments: [
    ("error", ErrorCode.outdated), ("error_chasm_unavailable", .chasmUnavailable),
    ("error_draft_conflict", .draftConflict), ("error_unknown_chat", .unknownChat),
    ("error_unknown_item", .unknownItem),
  ])
  func `Fixture has the error code of the package`(name: String, code: ErrorCode) throws {
    let error = try JSONDecoder().decode(ServerError.self, from: loadFixture(name))
    #expect(error.code == code)
  }

  @Test func `The image error has the error code of the package`() throws {
    let error = try JSONDecoder().decode(ImageError.self, from: loadFixture("image_error"))
    #expect(error.code == .unknownImage)
  }
}
