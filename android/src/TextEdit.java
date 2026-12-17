package app.tapskip.demo;

/** Pure text transformations for remote typing into one focused editable node. */
final class TextEdit {
    private TextEdit() {}

    static String replaceSelection(String text, int start, int end, String insert) {
        if (text == null || insert == null || start < 0 || end < start || end > text.length()) {
            return null;
        }
        return text.substring(0, start) + insert + text.substring(end);
    }

    /** Removes the selection, or the code point immediately before the caret. */
    static String backspace(String text, int start, int end) {
        if (text == null || start < 0 || end < start || end > text.length()) return null;
        if (start != end) return text.substring(0, start) + text.substring(end);
        if (start == 0) return null;
        int previous = text.offsetByCodePoints(start, -1);
        return text.substring(0, previous) + text.substring(start);
    }

    /** Caret position after backspace, or -1 when the edit is invalid/empty. */
    static int backspaceCaret(String text, int start, int end) {
        if (text == null || start < 0 || end < start || end > text.length()) return -1;
        if (start != end) return start;
        if (start == 0) return -1;
        return text.offsetByCodePoints(start, -1);
    }

    /** Removes the selection, or the code point immediately after the caret. */
    static String deleteForward(String text, int start, int end) {
        if (text == null || start < 0 || end < start || end > text.length()) return null;
        if (start != end) return text.substring(0, start) + text.substring(end);
        if (start >= text.length()) return null;
        int next = text.offsetByCodePoints(start, 1);
        return text.substring(0, start) + text.substring(next);
    }

    /** New {start,end} selection after a left/right arrow, or null if invalid. */
    static int[] moveCaret(String text, int start, int end, boolean right) {
        if (text == null || start < 0 || end < start || end > text.length()) return null;
        if (start != end) {
            int caret = right ? end : start;
            return new int[] {caret, caret};
        }
        int caret = start;
        if (right && caret < text.length()) caret = text.offsetByCodePoints(caret, 1);
        if (!right && caret > 0) caret = text.offsetByCodePoints(caret, -1);
        return new int[] {caret, caret};
    }
}
