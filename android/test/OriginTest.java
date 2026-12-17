package app.tapskip.demo;

public final class OriginTest {
    public static void main(String[] args) {
        String[] reject = {"", "http://demo.test", "file:///data", "javascript:alert(0)", "https://x@demo.test",
                "https://demo.test:65536", "https://demo.test:0", "https://demo.test:", "https://demo.test:00443",
                "https://demo.test./", "https://demo.test\\other", "https://demo.test%2f.other/", "https://0177.0.0.1",
                "https://127.1", "https://0x7f000001", "https://demo.test/path", "https://demo.test?x", "https://demo.test/#x"};
        for (String input : reject) {
            try { new Origin(input); throw new AssertionError(input); }
            catch (IllegalArgumentException expected) { }
        }
        Origin origin = new Origin("HTTPS://Demo.test:443/");
        assert origin.value.equals("https://demo.test");
        assert origin.accepts("https://demo.test/api?q=1#ok");
        assert !origin.accepts("https://demo.test:443@other.test/");
        assert !origin.accepts("https://other.demo.test/");
        assert !origin.accepts("https://demo.test.other/");
        assert !origin.accepts("https://demo.test:8443/");
        assert !origin.accepts("http://demo.test/");
        assert !origin.accepts(null);
        assert new Origin("https://192.168.2.1:8443").accepts("https://192.168.2.1:8443/");
        assert new Origin("https://[::1]").accepts("https://[::1]/");
        System.out.println("Origin tests passed (" + reject.length + " invalid inputs + 10 comparison checks)");
    }
}
