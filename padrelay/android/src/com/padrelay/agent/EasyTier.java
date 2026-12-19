package com.padrelay.agent;

import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.os.Build;

import java.io.File;
import java.io.IOException;

/** Official Android client packages. Existing clients and their VPN profiles are preserved. */
final class EasyTier {
    static final String PACKAGE = "com.kkrainbow.easytier";
    static final int MIN_SDK = 24;
    private static final String VERSION = "v2.6.4";
    private static final String DOWNLOAD =
            "https://github.com/EasyTier/EasyTier/releases/download/" + VERSION + "/";

    static final class Asset {
        final String name;
        final String digest;
        final long bytes;

        Asset(String name, String digest, long bytes) {
            this.name = name;
            this.digest = digest;
            this.bytes = bytes;
        }
    }

    private static final Asset ARM64 = new Asset("app-arm64-release.apk",
            "53444ada74838e91504ae8d3ee2688bc91ee9cf43f36b969c07de6af696f723c", 31389594);
    private static final Asset ARM = new Asset("app-arm-release.apk",
            "e2a7bd290efc9439d6d3735f1c47fa88e6cee2a2297095c233f705c6ffce1a1a", 22463400);

    private EasyTier() {}

    static Asset compatibleAsset() {
        if (Build.VERSION.SDK_INT < MIN_SDK) return null;
        for (String abi : Build.SUPPORTED_ABIS) {
            if ("arm64-v8a".equals(abi)) return ARM64;
            if ("armeabi-v7a".equals(abi)) return ARM;
        }
        return null;
    }

    static PackageInfo installed(Context context) {
        try {
            return context.getPackageManager().getPackageInfo(PACKAGE, 0);
        } catch (PackageManager.NameNotFoundException ignored) {
            return null;
        }
    }

    static Intent launchIntent(Context context) {
        return context.getPackageManager().getLaunchIntentForPackage(PACKAGE);
    }

    static synchronized File prepareInstall(Context context, Asset asset) throws IOException {
        File out = new File(ApkProvider.updateDir(context), "easytier-" + VERSION + "-" + asset.name);
        if (verified(context, out, asset)) return out;
        File tmp = new File(out.getParentFile(), out.getName() + ".part.apk");
        try {
            if (!Updater.download(DOWNLOAD + asset.name, tmp, asset.bytes, null)) {
                throw new IOException("下载失败，请检查设备能否访问 GitHub");
            }
            if (!verified(context, tmp, asset)) throw new IOException("EasyTier 安装包校验失败");
            if (out.exists() && !out.delete()) throw new IOException("无法更新 EasyTier 安装缓存");
            if (!tmp.renameTo(out)) throw new IOException("无法保存 EasyTier 安装包");
            return out;
        } finally {
            if (tmp.exists()) tmp.delete();
        }
    }

    private static boolean verified(Context context, File apk, Asset asset) {
        if (apk.length() != asset.bytes || !asset.digest.equals(Updater.sha256(apk))) return false;
        PackageInfo info = context.getPackageManager().getPackageArchiveInfo(apk.getPath(), 0);
        return info != null && PACKAGE.equals(info.packageName);
    }
}
