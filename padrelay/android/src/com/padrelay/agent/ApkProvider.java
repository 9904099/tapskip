package com.padrelay.agent;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;

import java.io.File;
import java.io.FileNotFoundException;

/**
 * 只做一件事：把下载好的 APK 以 content:// 暴露给系统安装器。
 *
 * minSdk 26 之后不能再用 file:// 传给别的 App（FileUriExposedException），
 * 而完整的 androidx FileProvider 要拉一个 AAR 进来，我们这套手工构建链不值当，
 * 干脆自己写一个最小实现：只允许读 cacheDir/update/ 下的文件。
 */
public class ApkProvider extends ContentProvider {

    public static final String AUTHORITY = "com.padrelay.agent.apk";

    public static File updateDir(android.content.Context c) {
        File d = new File(c.getCacheDir(), "update");
        if (!d.exists()) d.mkdirs();
        return d;
    }

    public static Uri uriFor(File f) {
        return Uri.parse("content://" + AUTHORITY + "/" + f.getName());
    }

    @Override public boolean onCreate() { return true; }

    @Override public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        String name = uri.getLastPathSegment();
        File f = new File(updateDir(getContext()), name);
        return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override public String getType(Uri uri) {
        return "application/vnd.android.package-archive";
    }

    @Override public Cursor query(Uri u, String[] p, String s, String[] a, String o) { return null; }
    @Override public Uri insert(Uri u, ContentValues v) { return null; }
    @Override public int delete(Uri u, String s, String[] a) { return 0; }
    @Override public int update(Uri u, ContentValues v, String s, String[] a) { return 0; }
}
