package ru.frunicate.app;

import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

final class StartupView extends LinearLayout {
    private static final int BACKGROUND = 0xff141416;
    private static final int PLACEHOLDER = 0xff28292e;
    private final LinearLayout skeleton;
    private final LinearLayout error;

    StartupView(Context context, Runnable retry) {
        super(context);
        setOrientation(VERTICAL);
        setClickable(true);
        setBackgroundColor(BACKGROUND);

        skeleton = new LinearLayout(context);
        skeleton.setOrientation(VERTICAL);
        skeleton.setPadding(dp(16), dp(10), dp(16), 0);
        skeleton.setClipToPadding(true);
        skeleton.setContentDescription("Frunicate загружается");
        addView(skeleton, new LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT));

        LinearLayout toolbar = row();
        toolbar.addView(block(36, 36, 18));
        View search = block(0, 34, 17);
        LayoutParams searchParams = new LayoutParams(0, dp(34), 1);
        searchParams.leftMargin = dp(12);
        toolbar.addView(search, searchParams);
        skeleton.addView(toolbar, new LayoutParams(LayoutParams.MATCH_PARENT, dp(50)));

        LinearLayout folders = row();
        for (int width : new int[]{48, 62, 104, 64}) {
            View tab = block(width, 14, 7);
            LayoutParams params = (LayoutParams) tab.getLayoutParams();
            params.rightMargin = dp(13);
            folders.addView(tab, params);
        }
        skeleton.addView(folders, new LayoutParams(LayoutParams.MATCH_PARENT, dp(40)));

        for (int i = 0; i < 10; i++) {
            LinearLayout item = row();
            item.addView(block(44, 44, 22));
            LinearLayout copy = new LinearLayout(context);
            copy.setOrientation(VERTICAL);
            LayoutParams copyParams = new LayoutParams(0, LayoutParams.WRAP_CONTENT, 1);
            copyParams.leftMargin = dp(12);
            item.addView(copy, copyParams);
            copy.addView(block(i % 2 == 0 ? 104 : 82, 13, 6));
            View preview = block(i % 3 == 0 ? 160 : 138, 10, 5);
            LayoutParams previewParams = (LayoutParams) preview.getLayoutParams();
            previewParams.topMargin = dp(8);
            copy.addView(preview, previewParams);
            skeleton.addView(item, new LayoutParams(LayoutParams.MATCH_PARENT, dp(63)));
        }

        error = new LinearLayout(context);
        error.setOrientation(VERTICAL);
        error.setGravity(Gravity.CENTER);
        error.setPadding(dp(24), dp(24), dp(24), dp(24));
        TextView title = new TextView(context);
        title.setText("Не удалось открыть Frunicate");
        title.setTextSize(18);
        title.setTextColor(Color.WHITE);
        title.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        title.setGravity(Gravity.CENTER);
        error.addView(title);
        TextView details = new TextView(context);
        details.setText("Проверьте подключение и повторите попытку");
        details.setTextColor(0xffa9abb3);
        details.setGravity(Gravity.CENTER);
        details.setPadding(0, dp(8), 0, dp(12));
        error.addView(details);
        Button reconnect = new Button(context);
        reconnect.setText("Повторить");
        reconnect.setAllCaps(false);
        reconnect.setBackgroundTintList(ColorStateList.valueOf(0xff65b9ef));
        reconnect.setTextColor(BACKGROUND);
        reconnect.setOnClickListener(view -> retry.run());
        error.addView(reconnect);
        error.setVisibility(GONE);
        addView(error, new LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT));
    }

    void loading() {
        skeleton.setVisibility(VISIBLE);
        error.setVisibility(GONE);
        setVisibility(VISIBLE);
    }

    void failed() {
        skeleton.setVisibility(GONE);
        error.setVisibility(VISIBLE);
        setVisibility(VISIBLE);
    }

    private LinearLayout row() {
        LinearLayout view = new LinearLayout(getContext());
        view.setGravity(Gravity.CENTER_VERTICAL);
        return view;
    }

    private View block(int width, int height, int radius) {
        View view = new View(getContext());
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(PLACEHOLDER);
        shape.setCornerRadius(dp(radius));
        view.setBackground(shape);
        view.setLayoutParams(new LayoutParams(dp(width), dp(height)));
        return view;
    }

    private int dp(int size) {
        return Math.round(size * getResources().getDisplayMetrics().density);
    }
}
