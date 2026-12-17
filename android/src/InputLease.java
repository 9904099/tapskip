package app.tapskip.demo;

/** Short-lived, session-bound input authorization token. Pure Java for host tests. */
final class InputLease {
    private String sessionId;
    private String sessionToken;
    private long until;

    synchronized void arm(String id, String token, long now) {
        if (id == null || id.isEmpty() || token == null || token.isEmpty()) {
            disarm();
            return;
        }
        sessionId = id;
        sessionToken = token;
        until = now + 10000;
    }

    synchronized void disarm() {
        sessionId = null;
        sessionToken = null;
        until = 0;
    }

    synchronized boolean ready(long now) {
        return sessionId != null && sessionToken != null && now < until;
    }

    synchronized boolean authorized(String id, String token, long now) {
        return sessionId != null && sessionId.equals(id) && sessionToken.equals(token) && now < until;
    }
}
