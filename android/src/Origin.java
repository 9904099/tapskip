package app.tapskip.demo;

import java.net.URI;
import java.util.Locale;

/** One explicitly entered HTTPS authority. Never compare by URL prefix. */
final class Origin {
    final String value;

    Origin(String text) {
        URI url = URI.create(text.trim());
        if (!("".equals(url.getRawPath()) || "/".equals(url.getRawPath()))
                || url.getRawQuery() != null || url.getRawFragment() != null) {
            throw new IllegalArgumentException();
        }
        value = canonical(url);
    }

    boolean accepts(String text) {
        if (text == null) return false;
        try {
            return value.equals(canonical(URI.create(text)));
        } catch (IllegalArgumentException invalid) {
            return false;
        }
    }

    private static String canonical(URI url) {
        String host = url.getHost();
        int port = url.getPort();
        if (!"https".equalsIgnoreCase(url.getScheme()) || host == null || host.endsWith(".")
                || host.contains("%") || url.getRawUserInfo() != null || port == 0 || port > 65535
                || !(host + (port == -1 ? "" : ":" + port)).equalsIgnoreCase(url.getRawAuthority())) {
            throw new IllegalArgumentException();
        }
        // Reject old-style numeric host forms that Chromium may rewrite to another address.
        String last = host.substring(host.lastIndexOf('.') + 1);
        if (last.matches("(?i)([0-9]+|0x[0-9a-f]*)")) {
            String[] octets = host.split("\\.");
            if (octets.length != 4) throw new IllegalArgumentException();
            for (String octet : octets) {
                if (!octet.matches("0|[1-9][0-9]{0,2}") || Integer.parseInt(octet) > 255) {
                    throw new IllegalArgumentException();
                }
            }
        }
        return "https://" + host.toLowerCase(Locale.ROOT) + (port == -1 || port == 443 ? "" : ":" + port);
    }
}
