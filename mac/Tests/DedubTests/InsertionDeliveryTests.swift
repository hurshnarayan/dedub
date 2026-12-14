@testable import DedubKit
import Testing

@Suite struct InsertionDeliveryTests {
    @Test func eventPostingIsUnconfirmed() {
        #expect(InsertionDelivery.afterEventPost(true) == .sentUnconfirmed)
        #expect(InsertionDelivery.afterEventPost(false) == .failed)
    }

    @Test func dispatchRequiresSameTargetAndUserActivity() {
        #expect(InsertionDelivery.permitsDispatch(targetPID: 1, frontmostPID: 1, focusUnchanged: true, activityUnchanged: true))
        #expect(!InsertionDelivery.permitsDispatch(targetPID: 1, frontmostPID: 2, focusUnchanged: true, activityUnchanged: true))
        #expect(!InsertionDelivery.permitsDispatch(targetPID: 1, frontmostPID: 1, focusUnchanged: false, activityUnchanged: true))
        #expect(!InsertionDelivery.permitsDispatch(targetPID: 1, frontmostPID: 1, focusUnchanged: true, activityUnchanged: false))
        #expect(!InsertionDelivery.permitsDispatch(targetPID: nil, frontmostPID: nil, focusUnchanged: true, activityUnchanged: true))
    }

    @Test func insertionCaretAccountsForSelectionAndUTF16() {
        let old = AccessibilityCaret.SelectionRange(location: 7, length: 3)
        let length = "क़𐐀".utf16.count
        let expected = AccessibilityCaret.SelectionRange(location: 11, length: 0)
        #expect(AccessibilityCaret.insertionCaretMatches(expected, selection: old, textLength: length))
        #expect(!AccessibilityCaret.insertionCaretMatches(old, selection: old, textLength: length))
        #expect(!AccessibilityCaret.insertionCaretMatches(.init(location: 12, length: 0), selection: old, textLength: length))
        #expect(!AccessibilityCaret.insertionCaretMatches(.init(location: 11, length: 1), selection: old, textLength: length))
    }
}
