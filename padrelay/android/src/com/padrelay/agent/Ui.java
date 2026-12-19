package com.padrelay.agent;

import android.app.Activity;
import android.content.Context;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.ColorFilter;
import android.graphics.Paint;
import android.graphics.PixelFormat;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.graphics.drawable.StateListDrawable;
import android.os.Build;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.Window;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

/**
 * 共用的界面工具：配色、字号、卡片、按钮、状态标签、输入框、Toast。
 *
 * 规范见 tapskip/docs/design.md。颜色取自 res/values(-night)/colors.xml，
 * 所以会跟随系统深色模式；这里只做「怎么画」，不碰任何业务逻辑。
 */
final class Ui {
    static final int BTN_PRIMARY = 0, BTN_SECONDARY = 1, BTN_DANGER = 2, BTN_TEXT = 3;
    static final int KIND_PHONE = 0, KIND_TABLET = 1, KIND_PC = 2;

    final Context ctx;
    final boolean dark;
    final float density;
    final int bg, surface, surface2, line, text, text2, text3, accent, accentSoft, ok, warn, danger;

    Ui(Context c) {
        ctx = c;
        dark = (c.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK)
                == Configuration.UI_MODE_NIGHT_YES;
        density = c.getResources().getDisplayMetrics().density;
        bg = c.getColor(R.color.pr_bg);
        surface = c.getColor(R.color.pr_surface);
        surface2 = c.getColor(R.color.pr_surface2);
        line = c.getColor(R.color.pr_line);
        text = c.getColor(R.color.pr_text);
        text2 = c.getColor(R.color.pr_text2);
        text3 = c.getColor(R.color.pr_text3);
        accent = c.getColor(R.color.pr_accent);
        accentSoft = c.getColor(R.color.pr_accent_soft);
        ok = c.getColor(R.color.pr_ok);
        warn = c.getColor(R.color.pr_warn);
        danger = c.getColor(R.color.pr_danger);
    }

    int dp(float v) { return Math.round(v * density); }

    static int alpha(int color, int a) { return (color & 0x00FFFFFF) | (a << 24); }

    // ------------------------------------------------------------ 窗口

    /** 状态栏 / 导航栏跟页面底色一致；浅色主题用深色图标。 */
    void applyWindow(Activity a) {
        Window w = a.getWindow();
        w.setStatusBarColor(bg);
        View decor = w.getDecorView();
        int flags = decor.getSystemUiVisibility();
        if (dark) flags &= ~View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
        else flags |= View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
        // 浅色导航栏图标要到 Android 8.1 才可靠；更老的系统导航栏保持深色，避免白底白图标。
        if (Build.VERSION.SDK_INT >= 27) {
            w.setNavigationBarColor(bg);
            final int lightNav = 0x00000010;  // View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR (API 26)
            if (dark) flags &= ~lightNav;
            else flags |= lightNav;
        } else if (dark) {
            w.setNavigationBarColor(bg);
        }
        decor.setSystemUiVisibility(flags);
        decor.setBackgroundColor(bg);
    }

    // ------------------------------------------------------------ 背景

    GradientDrawable rounded(int fill, float radiusDp, int stroke) {
        GradientDrawable g = new GradientDrawable();
        g.setColor(fill);
        g.setCornerRadius(dp(radiusDp));
        if (stroke != 0) g.setStroke(Math.max(1, dp(1)), stroke);
        return g;
    }

    /** 给任意背景加水波纹；mask 圆角与背景一致。 */
    Drawable ripple(Drawable content, float radiusDp, int rippleColor) {
        GradientDrawable mask = rounded(Color.WHITE, radiusDp, 0);
        return new RippleDrawable(ColorStateList.valueOf(rippleColor), content, mask);
    }

    int rippleOn(int base) {
        return base == accent || base == danger ? alpha(Color.WHITE, 0x40) : alpha(text, 0x1F);
    }

    /** 让一个 View 可点击并带水波纹反馈（保留原背景）。 */
    void clickable(View v, Drawable base, float radiusDp, View.OnClickListener l) {
        v.setBackground(ripple(base, radiusDp, alpha(text, 0x1F)));
        v.setClickable(true);
        v.setFocusable(true);
        v.setOnClickListener(l);
    }

    // ------------------------------------------------------------ 文字

    TextView text(CharSequence s, float sp, int color, boolean bold) {
        TextView t = new TextView(ctx);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        t.setIncludeFontPadding(true);
        if (bold) t.setTypeface(Typeface.create("sans-serif-medium", Typeface.BOLD));
        return t;
    }

    TextView title(String s) { return text(s, 20, text, true); }

    TextView helper(String s) {
        TextView t = text(s, 13, text2, false);
        t.setLineSpacing(dp(2), 1f);
        return t;
    }

    // ------------------------------------------------------------ 容器

    /** 卡片：surface 底、14dp 圆角；浅色有轻微阴影，深色靠边框。 */
    LinearLayout card() {
        LinearLayout c = new LinearLayout(ctx);
        c.setOrientation(LinearLayout.VERTICAL);
        c.setBackground(cardBg());
        c.setPadding(dp(16), dp(16), dp(16), dp(16));
        if (!dark) c.setElevation(dp(1));
        return c;
    }

    GradientDrawable cardBg() { return rounded(surface, 14, line); }

    LinearLayout.LayoutParams cardLp(int topMarginDp) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(topMarginDp);
        return lp;
    }

    /** 卡片标题行：左标题（可选副标题），右侧挂一个可选 View（通常是状态标签）。 */
    LinearLayout cardHeader(String title, String sub, View right) {
        LinearLayout row = new LinearLayout(ctx);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        LinearLayout col = new LinearLayout(ctx);
        col.setOrientation(LinearLayout.VERTICAL);
        col.addView(text(title, 17, text, true));
        if (sub != null) {
            TextView s = helper(sub);
            s.setPadding(0, dp(2), 0, 0);
            col.addView(s);
        }
        row.addView(col, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        if (right != null) {
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT);
            lp.leftMargin = dp(8);
            row.addView(right, lp);
        }
        return row;
    }

    /** 页面上的分组小标题（卡片外）。 */
    TextView sectionLabel(String s) {
        TextView t = text(s, 13, text2, true);
        t.setPadding(dp(4), dp(20), dp(4), dp(8));
        return t;
    }

    View divider() {
        View v = new View(ctx);
        v.setBackgroundColor(line);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, Math.max(1, dp(1) / 2 + 0));
        lp.topMargin = dp(12);
        lp.bottomMargin = dp(4);
        v.setLayoutParams(lp);
        return v;
    }

    View gap(int d) {
        View v = new View(ctx);
        v.setLayoutParams(new LinearLayout.LayoutParams(dp(d), dp(d)));
        return v;
    }

    // ------------------------------------------------------------ 按钮

    /** 按钮：最小 44dp 高；禁用时半透明。整行宽度请用 fullWidth()。 */
    Button button(String s, int style, View.OnClickListener l) {
        Button b = new Button(ctx) {
            @Override public void setEnabled(boolean enabled) {
                super.setEnabled(enabled);
                setAlpha(enabled ? 1f : 0.5f);
            }
        };
        b.setText(s);
        b.setAllCaps(false);
        b.setTextSize(15);
        b.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        b.setGravity(Gravity.CENTER);
        b.setMinHeight(dp(44));
        b.setMinimumHeight(dp(44));
        b.setMinWidth(dp(44));
        b.setMinimumWidth(dp(44));
        b.setPadding(dp(16), dp(10), dp(16), dp(10));
        b.setStateListAnimator(null);   // 去掉 Material 默认的按压抬升阴影
        b.setElevation(0);
        int fill, fg, stroke = 0;
        switch (style) {
            case BTN_PRIMARY: fill = accent; fg = Color.WHITE; break;
            case BTN_DANGER: fill = danger; fg = Color.WHITE; break;
            case BTN_TEXT: fill = Color.TRANSPARENT; fg = accent; break;
            default: fill = Color.TRANSPARENT; fg = text; stroke = line; break;
        }
        b.setTextColor(fg);
        b.setBackground(ripple(rounded(fill, 10, stroke), 10, rippleOn(fill)));
        b.setOnClickListener(l);
        return b;
    }

    /** 小号按钮：用在列表行 / 顶栏右侧，字小一号，触控高度仍 ≥ 44dp（含透明外边距）。 */
    Button smallButton(String s, int style, View.OnClickListener l) {
        Button b = button(s, style, l);
        b.setTextSize(13);
        b.setMinHeight(dp(36));
        b.setMinimumHeight(dp(36));
        b.setPadding(dp(12), dp(6), dp(12), dp(6));
        return b;
    }

    /** 小号按钮在行里的布局：上下各 4dp 外边距，触控区合计 44dp。 */
    LinearLayout.LayoutParams smallLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, dp(36));
        lp.topMargin = dp(4);
        lp.bottomMargin = dp(4);
        return lp;
    }

    LinearLayout.LayoutParams fullWidth(int topMarginDp) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(topMarginDp);
        return lp;
    }

    /** 两个按钮并排，间隔 8dp。 */
    LinearLayout buttonRow(View a, View b, int topMarginDp) {
        LinearLayout row = new LinearLayout(ctx);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.addView(a, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1);
        lp.leftMargin = dp(8);
        row.addView(b, lp);
        row.setLayoutParams(fullWidth(topMarginDp));
        return row;
    }

    // ------------------------------------------------------------ 输入框

    /** 带标签和可选说明文字的输入框；获得焦点时边框变主色。 */
    EditText field(LinearLayout parent, String label, String value, String helperText, int inputType) {
        TextView t = text(label, 13, text2, true);
        t.setPadding(0, dp(12), 0, dp(6));
        parent.addView(t);
        EditText e = new EditText(ctx);
        e.setText(value);
        e.setTextSize(15);
        e.setTextColor(text);
        e.setHintTextColor(text3);
        e.setSingleLine(true);
        e.setInputType(inputType);
        e.setImeOptions(EditorInfo.IME_ACTION_NEXT);
        e.setMinHeight(dp(48));
        e.setMinimumHeight(dp(48));
        e.setPadding(dp(12), dp(10), dp(12), dp(10));
        StateListDrawable sl = new StateListDrawable();
        GradientDrawable focused = rounded(surface2, 10, 0);
        focused.setStroke(dp(1.5f), accent);
        sl.addState(new int[]{android.R.attr.state_focused}, focused);
        sl.addState(new int[]{}, rounded(surface2, 10, line));
        e.setBackground(sl);
        parent.addView(e, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));
        if (helperText != null) {
            TextView h = text(helperText, 12, text3, false);
            h.setPadding(dp(2), dp(4), 0, 0);
            parent.addView(h);
        }
        return e;
    }

    // ------------------------------------------------------------ 状态标签

    /** 状态标签：圆角胶囊 + 8dp 圆点 + 文字，颜色加文字双重表达。 */
    final class Pill extends LinearLayout {
        private final TextView label;
        private final GradientDrawable dotBg, pillBg;

        Pill(String s, int color) {
            super(ctx);
            setOrientation(HORIZONTAL);
            setGravity(Gravity.CENTER_VERTICAL);
            pillBg = new GradientDrawable();
            pillBg.setCornerRadius(dp(999));
            setBackground(pillBg);
            setPadding(dp(9), dp(4), dp(10), dp(4));
            View dot = new View(ctx);
            dotBg = new GradientDrawable();
            dotBg.setShape(GradientDrawable.OVAL);
            dot.setBackground(dotBg);
            addView(dot, new LayoutParams(dp(8), dp(8)));
            label = text("", 12, color, true);
            label.setSingleLine(true);
            label.setPadding(dp(6), 0, 0, 0);
            addView(label);
            set(s, color);
        }

        void set(String s, int color) {
            label.setText(s);
            // 离线用的 text3 做文字太淡，文字退一级用 text2，圆点保持灰
            label.setTextColor(color == text3 ? text2 : color);
            dotBg.setColor(color);
            pillBg.setColor(alpha(color, dark ? 0x2E : 0x1F));
            setContentDescription(s);
        }
    }

    Pill pill(String s, int color) { return new Pill(s, color); }

    /** 一行状态检查项：圆点 + 名称 + 当前值 + 可选的修复按钮。 */
    final class StatusRow extends LinearLayout {
        private final TextView value;
        private final GradientDrawable dotBg;
        private final Button action;

        StatusRow(String name) {
            super(ctx);
            setOrientation(HORIZONTAL);
            setGravity(Gravity.CENTER_VERTICAL);
            setMinimumHeight(dp(44));
            View dot = new View(ctx);
            dotBg = new GradientDrawable();
            dotBg.setShape(GradientDrawable.OVAL);
            dot.setBackground(dotBg);
            LayoutParams dl = new LayoutParams(dp(8), dp(8));
            dl.rightMargin = dp(10);
            addView(dot, dl);
            LinearLayout col = new LinearLayout(ctx);
            col.setOrientation(VERTICAL);
            col.addView(text(name, 14, text, false));
            value = text("", 12, text2, false);
            value.setMaxLines(2);
            value.setEllipsize(TextUtils.TruncateAt.END);
            col.addView(value);
            col.setPadding(0, dp(4), 0, dp(4));
            addView(col, new LayoutParams(0, LayoutParams.WRAP_CONTENT, 1));
            action = smallButton("", BTN_SECONDARY, null);
            action.setVisibility(GONE);
            LayoutParams al = smallLp();
            al.leftMargin = dp(8);
            addView(action, al);
        }

        void set(String v, int color, String actionText, View.OnClickListener l) {
            value.setText(v);
            value.setTextColor(color == ok || color == text3 ? text2 : color);
            dotBg.setColor(color);
            if (actionText == null) {
                action.setVisibility(GONE);
                action.setOnClickListener(null);
            } else {
                action.setText(actionText);
                action.setOnClickListener(l);
                action.setVisibility(VISIBLE);
            }
        }
    }

    StatusRow statusRow(String name) { return new StatusRow(name); }

    /** 设置项：标题 + 说明 + 右侧按钮，整行至少 44dp。 */
    LinearLayout actionRow(String title, String help, Button btn) {
        LinearLayout row = new LinearLayout(ctx);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setMinimumHeight(dp(52));
        row.setPadding(0, dp(6), 0, dp(6));
        LinearLayout col = new LinearLayout(ctx);
        col.setOrientation(LinearLayout.VERTICAL);
        col.addView(text(title, 15, text, false));
        if (help != null) {
            TextView h = text(help, 12, text3, false);
            h.setPadding(0, dp(2), 0, 0);
            col.addView(h);
        }
        row.addView(col, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        LinearLayout.LayoutParams bl = smallLp();
        bl.leftMargin = dp(12);
        row.addView(btn, bl);
        return row;
    }

    // ------------------------------------------------------------ Toast

    void toast(String s) { toast(s, false, Toast.LENGTH_SHORT); }

    /** 屏幕底部居中的深色 Toast；错误带 danger 色左边条。系统不允许自定义视图时退回普通 Toast。 */
    void toast(String s, boolean error, int duration) {
        try {
            LinearLayout box = new LinearLayout(ctx);
            box.setOrientation(LinearLayout.HORIZONTAL);
            box.setBackground(rounded(0xF01B2430, 10, dark ? line : 0));
            box.setClipToOutline(true);
            box.setElevation(dp(6));
            if (error) {
                View bar = new View(ctx);
                bar.setBackgroundColor(danger);
                box.addView(bar, new LinearLayout.LayoutParams(dp(4), LinearLayout.LayoutParams.MATCH_PARENT));
            }
            TextView t = text(s, 14, Color.WHITE, false);
            t.setPadding(dp(error ? 12 : 16), dp(11), dp(16), dp(11));
            t.setMaxWidth(dp(320));
            box.addView(t);
            Toast toast = new Toast(ctx);
            toast.setView(box);
            toast.setDuration(duration);
            toast.setGravity(Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL, 0, dp(72));
            toast.show();
        } catch (Exception e) {
            Toast.makeText(ctx, s, duration).show();
        }
    }

    // ------------------------------------------------------------ 品牌 & 图标

    /** 顶栏左侧的品牌方块：主色渐变 + 白色 P。 */
    TextView brandMark() {
        TextView t = text("P", 17, Color.WHITE, true);
        t.setGravity(Gravity.CENTER);
        GradientDrawable g = new GradientDrawable(GradientDrawable.Orientation.TL_BR,
                new int[]{0xFF4C8DFF, 0xFF3564D8});
        g.setCornerRadius(dp(10));
        t.setBackground(g);
        return t;
    }

    /** design.md §5：pc- 开头 → 电脑；短边 ≥1200 或长宽比 <1.5 → 平板；否则手机。 */
    static int deviceKind(String id, int w, int h) {
        if (id != null && id.toLowerCase().startsWith("pc-")) return KIND_PC;
        int s = Math.min(w, h), l = Math.max(w, h);
        if (s > 0 && (s >= 1200 || l / (float) s < 1.5f)) return KIND_TABLET;
        return KIND_PHONE;
    }

    static String kindName(int kind) {
        return kind == KIND_PC ? "电脑" : kind == KIND_TABLET ? "平板" : "手机";
    }

    Drawable deviceIcon(int kind, int color, int sizeDp) {
        return new DeviceIcon(kind, color, dp(sizeDp));
    }

    /** 线框设备图标（手机 / 平板 / 电脑），不依赖任何图片资源。 */
    static final class DeviceIcon extends Drawable {
        private final int kind, size;
        private final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final RectF r = new RectF();

        DeviceIcon(int kind, int color, int size) {
            this.kind = kind;
            this.size = size;
            p.setColor(color);
            p.setStyle(Paint.Style.STROKE);
            p.setStrokeCap(Paint.Cap.ROUND);
            p.setStrokeWidth(Math.max(1.5f, size * 0.085f));
        }

        @Override public void draw(Canvas c) {
            float w = getBounds().width(), h = getBounds().height();
            float s = Math.min(w, h);
            float ox = getBounds().left + (w - s) / 2f, oy = getBounds().top + (h - s) / 2f;
            float sw = p.getStrokeWidth();
            p.setStyle(Paint.Style.STROKE);
            if (kind == KIND_PC) {
                r.set(ox + s * 0.08f, oy + s * 0.16f, ox + s * 0.92f, oy + s * 0.70f);
                c.drawRoundRect(r, s * 0.07f, s * 0.07f, p);
                c.drawLine(ox + s * 0.5f, oy + s * 0.70f, ox + s * 0.5f, oy + s * 0.84f, p);
                c.drawLine(ox + s * 0.30f, oy + s * 0.86f, ox + s * 0.70f, oy + s * 0.86f, p);
            } else if (kind == KIND_TABLET) {
                r.set(ox + s * 0.14f, oy + s * 0.08f, ox + s * 0.86f, oy + s * 0.92f);
                c.drawRoundRect(r, s * 0.09f, s * 0.09f, p);
                p.setStyle(Paint.Style.FILL);
                c.drawCircle(ox + s * 0.5f, oy + s * 0.81f, sw * 0.6f, p);
            } else {
                r.set(ox + s * 0.27f, oy + s * 0.06f, ox + s * 0.73f, oy + s * 0.94f);
                c.drawRoundRect(r, s * 0.10f, s * 0.10f, p);
                c.drawLine(ox + s * 0.43f, oy + s * 0.82f, ox + s * 0.57f, oy + s * 0.82f, p);
            }
        }

        @Override public int getIntrinsicWidth() { return size; }
        @Override public int getIntrinsicHeight() { return size; }
        @Override public void setAlpha(int a) { p.setAlpha(a); }
        @Override public void setColorFilter(ColorFilter cf) { p.setColorFilter(cf); }
        @Override public int getOpacity() { return PixelFormat.TRANSLUCENT; }
    }

    // ------------------------------------------------------------ 被控端状态

    /**
     * 本机被控端的总体状态（只读静态标志，不触发 root 探测）：
     * 被控中 / 等待授权 / 连接中 / 在线 / 离线 / 未启用。
     */
    void applyAgentState(Pill p, Prefs prefs) {
        if (!prefs.agentOn() || !prefs.configured()) { p.set("未启用", text3); return; }
        boolean root = Boolean.TRUE.equals(Root.known());
        if (AgentService.isWatching()) p.set("被控中", danger);
        else if (!AgentService.alive) p.set("离线", text3);
        else if (!AgentService.isRegistered()) p.set("连接中", warn);
        else if (!root && !AgentService.projectionReady) p.set("等待授权", warn);
        else p.set("在线", ok);
    }
}
