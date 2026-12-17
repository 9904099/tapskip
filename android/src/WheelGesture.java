package app.tapskip.demo;

/** Maps workbench wheel deltas to an AccessibilityService swipe gesture. */
final class WheelGesture {
    private WheelGesture() {}

    /**
     * Returns {x0,y0,x1,y1} for the dominant wheel axis, or null for no
     * movement. Workbench deltas are negated browser deltas: negative Y means
     * scroll down and negative X means scroll right, so both produce a swipe
     * toward the start of the screen.
     */
    static float[] swipe(float deltaX, float deltaY, float width, float height) {
        if (!(width > 0f) || !(height > 0f) ||
            (Math.abs(deltaX) < 0.001f && Math.abs(deltaY) < 0.001f)) {
            return null;
        }
        float cx = width / 2f, cy = height / 2f;
        if (Math.abs(deltaX) > Math.abs(deltaY)) {
            float direction = deltaX < 0f ? 1f : -1f;
            return new float[] {cx, cy, cx - direction * width * .35f, cy};
        }
        float direction = deltaY < 0f ? 1f : -1f;
        return new float[] {cx, cy, cx, cy - direction * height * .35f};
    }
}
