package app.tapskip.demo;

public final class InputLeaseTest {
    public static void main(String[] args) {
        InputLease lease = new InputLease();
        assert !lease.ready(0);
        lease.arm("session-1", "token-a", 1000);
        assert lease.ready(1001);
        assert lease.authorized("session-1", "token-a", 1001);
        assert !lease.authorized("session-2", "token-a", 1001);
        assert !lease.authorized("session-1", "token-b", 1001);
        assert !lease.authorized("session-1", "token-a", 11000);
        assert !lease.ready(11000);
        lease.arm("session-1", "token-2", 2000);
        assert !lease.authorized("session-1", "token-a", 2001);
        assert lease.authorized("session-1", "token-2", 2001);
        lease.disarm();
        assert !lease.ready(2001) && !lease.authorized("session-1", "token-2", 2001);
        lease.arm("", "token", 1);
        assert !lease.ready(2);
        lease.arm("id", "", 1);
        assert !lease.ready(2);
        System.out.println("InputLease tests passed (session binding, token rotation, expiry, disarm)");
    }
}
