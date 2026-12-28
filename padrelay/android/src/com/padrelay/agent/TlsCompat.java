package com.padrelay.agent;

import android.os.Build;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.lang.reflect.Method;
import java.net.HttpURLConnection;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.CertificateException;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

import javax.net.ssl.HostnameVerifier;
import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.SNIHostName;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLPeerUnverifiedException;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

/**
 * Android 6.0/7.0 (API 23-25) 兼容 TLS 辅助：
 * 1) 旧系统 /system/etc/security/cacerts 缺少 Let's Encrypt ISRG Root X1/X2，
 *    在此合并「系统默认信任库 + 内置 ISRG Root X1/X2」，不削弱证书校验；
 * 2) 统一开启 TLSv1.2/TLSv1.3，并在 API 23 上通过 Conscrypt setHostname 补齐 SNI。
 */
public final class TlsCompat {

    // Official Let's Encrypt ISRG Root X1 (valid until 2035-06-04)
    private static final String ISRG_ROOT_X1 =
            "-----BEGIN CERTIFICATE-----\n" +
            "MIIFazCCA1OgAwIBAgIRAIIQz7DSQONZRGPgu2OCiwAwDQYJKoZIhvcNAQELBQAw\n" +
            "TzELMAkGA1UEBhMCVVMxKTAnBgNVBAoTIEludGVybmV0IFNlY3VyaXR5IFJlc2Vh\n" +
            "cmNoIEdyb3VwMRUwEwYDVQQDEwxJU1JHIFJvb3QgWDEwHhcNMTUwNjA0MTEwNDM4\n" +
            "WhcNMzUwNjA0MTEwNDM4WjBPMQswCQYDVQQGEwJVUzEpMCcGA1UEChMgSW50ZXJu\n" +
            "ZXQgU2VjdXJpdHkgUmVzZWFyY2ggR3JvdXAxFTATBgNVBAMTDElTUkcgUm9vdCBY\n" +
            "MTCCAiIwDQYJKoZIhvcNAQEBBQADggIPADCCAgoCggIBAK3oJHP0FDfzm54rVygc\n" +
            "h77ct984kIxuPOZXoHj3dcKi/vVqbvYATyjb3miGbESTtrFj/RQSa78f0uoxmyF+\n" +
            "0TM8ukj13Xnfs7j/EvEhmkvBioZxaUpmZmyPfjxwv60pIgbz5MDmgK7iS4+3mX6U\n" +
            "A5/TR5d8mUgjU+g4rk8Kb4Mu0UlXjIB0ttov0DiNewNwIRt18jA8+o+u3dpjq+sW\n" +
            "T8KOEUt+zwvo/7V3LvSye0rgTBIlDHCNAymg4VMk7BPZ7hm/ELNKjD+Jo2FR3qyH\n" +
            "B5T0Y3HsLuJvW5iB4YlcNHlsdu87kGJ55tukmi8mxdAQ4Q7e2RCOFvu396j3x+UC\n" +
            "B5iPNgiV5+I3lg02dZ77DnKxHZu8A/lJBdiB3QW0KtZB6awBdpUKD9jf1b0SHzUv\n" +
            "KBds0pjBqAlkd25HN7rOrFleaJ1/ctaJxQZBKT5ZPt0m9STJEadao0xAH0ahmbWn\n" +
            "OlFuhjuefXKnEgV4We0+UXgVCwOPjdAvBbI+e0ocS3MFEvzG6uBQE3xDk3SzynTn\n" +
            "jh8BCNAw1FtxNrQHusEwMFxIt4I7mKZ9YIqioymCzLq9gwQbooMDQaHWBfEbwrbw\n" +
            "qHyGO0aoSCqI3Haadr8faqU9GY/rOPNk3sgrDQoo//fb4hVC1CLQJ13hef4Y53CI\n" +
            "rU7m2Ys6xt0nUW7/vGT1M0NPAgMBAAGjQjBAMA4GA1UdDwEB/wQEAwIBBjAPBgNV\n" +
            "HRMBAf8EBTADAQH/MB0GA1UdDgQWBBR5tFnme7bl5AFzgAiIyBpY9umbbjANBgkq\n" +
            "hkiG9w0BAQsFAAOCAgEAVR9YqbyyqFDQDLHYGmkgJykIrGF1XIpu+ILlaS/V9lZL\n" +
            "ubhzEFnTIZd+50xx+7LSYK05qAvqFyFWhfFQDlnrzuBZ6brJFe+GnY+EgPbk6ZGQ\n" +
            "3BebYhtF8GaV0nxvwuo77x/Py9auJ/GpsMiu/X1+mvoiBOv/2X/qkSsisRcOj/KK\n" +
            "NFtY2PwByVS5uCbMiogziUwthDyC3+6WVwW6LLv3xLfHTjuCvjHIInNzktHCgKQ5\n" +
            "ORAzI4JMPJ+GslWYHb4phowim57iaztXOoJwTdwJx4nLCgdNbOhdjsnvzqvHu7Ur\n" +
            "TkXWStAmzOVyyghqpZXjFaH3pO3JLF+l+/+sKAIuvtd7u+Nxe5AW0wdeRlN8NwdC\n" +
            "jNPElpzVmbUq4JUagEiuTDkHzsxHpFKVK7q4+63SM1N95R1NbdWhscdCb+ZAJzVc\n" +
            "oyi3B43njTOQ5yOf+1CceWxG1bQVs5ZufpsMljq4Ui0/1lvh+wjChP4kqKOJ2qxq\n" +
            "4RgqsahDYVvTH9w7jXbyLeiNdd8XM2w9U/t7y0Ff/9yi0GE44Za4rF2LN9d11TPA\n" +
            "mRGunUHBcnWEvgJBQl9nJEiU0Zsnvgc/ubhPgXRR4Xq37Z0j4r7g1SgEEzwxA57d\n" +
            "emyPxgcYxn/eR44/KJ4EBs+lVDR3veyJm+kXQ99b21/+jh5Xos1AnX5iItreGCc=\n" +
            "-----END CERTIFICATE-----\n";

    // Official Let's Encrypt ISRG Root X2 (valid until 2040-09-17)
    private static final String ISRG_ROOT_X2 =
            "-----BEGIN CERTIFICATE-----\n" +
            "MIICGzCCAaGgAwIBAgIQQdKd0XLq7qeAwSxs6S+HUjAKBggqhkjOPQQDAzBPMQsw\n" +
            "CQYDVQQGEwJVUzEpMCcGA1UEChMgSW50ZXJuZXQgU2VjdXJpdHkgUmVzZWFyY2gg\n" +
            "R3JvdXAxFTATBgNVBAMTDElTUkcgUm9vdCBYMjAeFw0yMDA5MDQwMDAwMDBaFw00\n" +
            "MDA5MTcxNjAwMDBaME8xCzAJBgNVBAYTAlVTMSkwJwYDVQQKEyBJbnRlcm5ldCBT\n" +
            "ZWN1cml0eSBSZXNlYXJjaCBHcm91cDEVMBMGA1UEAxMMSVNSRyBSb290IFgyMHYw\n" +
            "EAYHKoZIzj0CAQYFK4EEACIDYgAEzZvVn4CDCuwJSvMWSj5cz3es3mcFDR0HttwW\n" +
            "+1qLFNvicWDEukWVEYmO6gbf9yoWHKS5xcUy4APgHoIYOIvXRdgKam7mAHf7AlF9\n" +
            "ItgKbppbd9/w+kHsOdx1ymgHDB/qo0IwQDAOBgNVHQ8BAf8EBAMCAQYwDwYDVR0T\n" +
            "AQH/BAUwAwEB/zAdBgNVHQ4EFgQUfEKWrt5LSDv6kviejM9ti6lyN5UwCgYIKoZI\n" +
            "zj0EAwMDaAAwZQIwe3lORlCEwkSHRhtFcP9Ymd70/aTSVaYgLXTWNLxBo1BfASdW\n" +
            "tL4ndQavEi51mI38AjEAi/V3bNTIZargCyzuFJ0nN6T5U6VR5CmD1/iQMVtCnwr1\n" +
            "/q4AaOeMSQ+2b1tbFfLn\n" +
            "-----END CERTIFICATE-----\n";

    private static volatile SSLSocketFactory cachedFactory;

    private TlsCompat() {}

    public static void configure(HttpURLConnection conn) {
        if (conn instanceof HttpsURLConnection) {
            SSLSocketFactory sf = socketFactory();
            if (sf != null) {
                ((HttpsURLConnection) conn).setSSLSocketFactory(sf);
            }
        }
    }

    public static SSLSocket connectSocket(String host, int port, int connectTimeoutMs) throws IOException {
        Socket raw = new Socket();
        raw.connect(new InetSocketAddress(host, port), connectTimeoutMs);
        SSLSocketFactory sf = socketFactory();
        if (sf == null) sf = (SSLSocketFactory) SSLSocketFactory.getDefault();
        SSLSocket ss = (SSLSocket) sf.createSocket(raw, host, port, true);
        prepareSocket(ss, host);
        ss.startHandshake();
        HostnameVerifier hv = HttpsURLConnection.getDefaultHostnameVerifier();
        if (!hv.verify(host, ss.getSession())) {
            try { ss.close(); } catch (IOException ignored) {}
            throw new SSLPeerUnverifiedException("Hostname verification failed for " + host);
        }
        return ss;
    }

    public static SSLSocketFactory socketFactory() {
        SSLSocketFactory f = cachedFactory;
        if (f != null) return f;
        synchronized (TlsCompat.class) {
            if (cachedFactory != null) return cachedFactory;
            try {
                X509TrustManager sysTm = findX509TrustManager(null);
                KeyStore extraKs = KeyStore.getInstance(KeyStore.getDefaultType());
                extraKs.load(null, null);
                CertificateFactory cf = CertificateFactory.getInstance("X.509");
                extraKs.setCertificateEntry("isrg_root_x1",
                        cf.generateCertificate(new ByteArrayInputStream(ISRG_ROOT_X1.getBytes(StandardCharsets.US_ASCII))));
                extraKs.setCertificateEntry("isrg_root_x2",
                        cf.generateCertificate(new ByteArrayInputStream(ISRG_ROOT_X2.getBytes(StandardCharsets.US_ASCII))));
                X509TrustManager extraTm = findX509TrustManager(extraKs);

                final X509TrustManager primary = sysTm;
                final X509TrustManager fallback = extraTm;
                X509TrustManager merged = new X509TrustManager() {
                    @Override
                    public void checkClientTrusted(X509Certificate[] chain, String authType) throws CertificateException {
                        if (primary != null) primary.checkClientTrusted(chain, authType);
                        else if (fallback != null) fallback.checkClientTrusted(chain, authType);
                        else throw new CertificateException("No TrustManager available");
                    }

                    @Override
                    public void checkServerTrusted(X509Certificate[] chain, String authType) throws CertificateException {
                        CertificateException firstErr = null;
                        if (primary != null) {
                            try {
                                primary.checkServerTrusted(chain, authType);
                                return;
                            } catch (CertificateException e) {
                                firstErr = e;
                            }
                        }
                        if (fallback != null) {
                            fallback.checkServerTrusted(chain, authType);
                            return;
                        }
                        if (firstErr != null) throw firstErr;
                        throw new CertificateException("No TrustManager available");
                    }

                    @Override
                    public X509Certificate[] getAcceptedIssuers() {
                        List<X509Certificate> all = new ArrayList<>();
                        if (primary != null) all.addAll(Arrays.asList(primary.getAcceptedIssuers()));
                        if (fallback != null) all.addAll(Arrays.asList(fallback.getAcceptedIssuers()));
                        return all.toArray(new X509Certificate[0]);
                    }
                };

                SSLContext ctx = SSLContext.getInstance("TLS");
                ctx.init(null, new TrustManager[]{merged}, null);
                cachedFactory = new CompatSocketFactory(ctx.getSocketFactory());
            } catch (Exception e) {
                cachedFactory = (SSLSocketFactory) SSLSocketFactory.getDefault();
            }
            return cachedFactory;
        }
    }

    private static X509TrustManager findX509TrustManager(KeyStore ks) throws Exception {
        TrustManagerFactory tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        tmf.init(ks);
        for (TrustManager tm : tmf.getTrustManagers()) {
            if (tm instanceof X509TrustManager) return (X509TrustManager) tm;
        }
        return null;
    }

    static void prepareSocket(Socket s, String host) {
        if (!(s instanceof SSLSocket)) return;
        SSLSocket ss = (SSLSocket) s;
        String[] supported = ss.getSupportedProtocols();
        if (supported != null) {
            List<String> want = new ArrayList<>();
            for (String p : supported) {
                if ("TLSv1.3".equals(p) || "TLSv1.2".equals(p)) want.add(p);
            }
            if (!want.isEmpty()) {
                ss.setEnabledProtocols(want.toArray(new String[0]));
            }
        }
        if (host != null && !host.isEmpty()) {
            if (Build.VERSION.SDK_INT >= 24) {
                try {
                    SSLParameters p = ss.getSSLParameters();
                    p.setServerNames(Collections.singletonList(new SNIHostName(host)));
                    ss.setSSLParameters(p);
                } catch (Exception ignored) {}
            } else {
                try {
                    Method m = ss.getClass().getMethod("setHostname", String.class);
                    m.invoke(ss, host);
                } catch (Exception ignored) {}
            }
        }
    }

    private static final class CompatSocketFactory extends SSLSocketFactory {
        private final SSLSocketFactory delegate;

        CompatSocketFactory(SSLSocketFactory delegate) {
            this.delegate = delegate;
        }

        @Override public String[] getDefaultCipherSuites() { return delegate.getDefaultCipherSuites(); }
        @Override public String[] getSupportedCipherSuites() { return delegate.getSupportedCipherSuites(); }

        @Override
        public Socket createSocket(Socket s, String host, int port, boolean autoClose) throws IOException {
            Socket out = delegate.createSocket(s, host, port, autoClose);
            prepareSocket(out, host);
            return out;
        }

        @Override
        public Socket createSocket(String host, int port) throws IOException {
            Socket out = delegate.createSocket(host, port);
            prepareSocket(out, host);
            return out;
        }

        @Override
        public Socket createSocket(String host, int port, InetAddress localHost, int localPort) throws IOException {
            Socket out = delegate.createSocket(host, port, localHost, localPort);
            prepareSocket(out, host);
            return out;
        }

        @Override
        public Socket createSocket(InetAddress host, int port) throws IOException {
            Socket out = delegate.createSocket(host, port);
            prepareSocket(out, null);
            return out;
        }

        @Override
        public Socket createSocket(InetAddress address, int port, InetAddress localAddress, int localPort) throws IOException {
            Socket out = delegate.createSocket(address, port, localAddress, localPort);
            prepareSocket(out, null);
            return out;
        }
    }
}
