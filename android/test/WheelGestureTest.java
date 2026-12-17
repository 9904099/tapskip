package app.tapskip.demo;

public final class WheelGestureTest {
    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        float[] down = WheelGesture.swipe(0, -80, 1080, 2400);
        check(down != null && down[2] == 540f && down[3] < 1200f,
                "negative deltaY must swipe up to scroll content down");
        float[] up = WheelGesture.swipe(0, 80, 1080, 2400);
        check(up != null && up[3] > 1200f, "positive deltaY must swipe down");
        float[] right = WheelGesture.swipe(-80, 0, 1080, 2400);
        check(right != null && right[2] < 540f && right[3] == 1200f,
                "negative deltaX must swipe left to scroll content right");
        float[] left = WheelGesture.swipe(80, 0, 1080, 2400);
        check(left != null && left[2] > 540f, "positive deltaX must swipe right");
        float[] diagonal = WheelGesture.swipe(10, -200, 1000, 2000);
        check(diagonal != null && diagonal[2] == 500f, "vertical axis should dominate");
        check(WheelGesture.swipe(0, 0, 1080, 2400) == null, "zero movement must not gesture");
        check(WheelGesture.swipe(10, 20, 0, 2400) == null, "invalid width must not gesture");
        System.out.println("WheelGesture tests passed (axes, direction, zero, invalid)");
    }
}
