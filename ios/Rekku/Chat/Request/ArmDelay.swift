import SwiftUI

extension View {
  /// Sets `armedKey` to `key` half a second after the view appears or `key` changes. Turn on a
  /// button only while both are equal. So a tap that was meant for what was there before does
  /// nothing: the button is off from the first frame of the change.
  func arm<Key: Equatable>(_ armedKey: Binding<Key?>, for key: Key) -> some View {
    task(id: key) {
      // Else the button is on at once when `key` changes and comes back within the half second.
      armedKey.wrappedValue = nil
      try? await Task.sleep(for: .milliseconds(500))
      guard !Task.isCancelled else { return }
      armedKey.wrappedValue = key
    }
  }
}
