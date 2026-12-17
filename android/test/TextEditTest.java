package app.tapskip.demo;

public final class TextEditTest {
    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        check("abced".equals(TextEdit.replaceSelection("aced", 1, 1, "b")), "insert at caret");
        check("abXef".equals(TextEdit.replaceSelection("abcdef", 2, 4, "X")), "replace selection");
        check("a😀b".equals(TextEdit.replaceSelection("ab", 1, 1, "😀")), "unicode insertion");
        check("ac".equals(TextEdit.backspace("abc", 2, 2)), "backspace normal");
        check("ab".equals(TextEdit.backspace("ab😀", 2, 4)), "backspace selection");
        check("a".equals(TextEdit.backspace("a😀", 3, 3)), "backspace surrogate pair");
        check(TextEdit.backspace("abc", 0, 0) == null, "backspace at start");
        check(TextEdit.backspaceCaret("abc", 2, 2) == 1, "caret after backspace");
        check(TextEdit.backspaceCaret("a😀", 3, 3) == 1, "caret after surrogate backspace");
        check(TextEdit.backspaceCaret("abc", 1, 3) == 1, "caret after selection delete");
        check("acd".equals(TextEdit.deleteForward("abcd", 1, 1)), "forward delete");
        check("ab".equals(TextEdit.deleteForward("a😀b", 1, 1)), "forward delete surrogate pair");
        check(TextEdit.deleteForward("abc", 3, 3) == null, "forward delete at end");
        int[] left = TextEdit.moveCaret("abc", 2, 2, false);
        check(left != null && left[0] == 1 && left[1] == 1, "left arrow");
        int[] right = TextEdit.moveCaret("abc", 2, 2, true);
        check(right != null && right[0] == 3 && right[1] == 3, "right arrow");
        int[] collapse = TextEdit.moveCaret("abcdef", 1, 4, false);
        check(collapse != null && collapse[0] == 1 && collapse[1] == 1, "selection collapse");
        int[] emoji = TextEdit.moveCaret("a😀b", 1, 1, true);
        check(emoji != null && emoji[0] == 3 && emoji[1] == 3, "surrogate arrow");
        check(TextEdit.replaceSelection("abc", 2, 1, "x") == null, "reversed bounds");
        System.out.println("TextEdit tests passed (insert, selection, Unicode, delete, arrow caret)");
    }
}
