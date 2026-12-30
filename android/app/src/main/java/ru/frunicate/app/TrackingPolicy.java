package ru.frunicate.app;

enum TrackingPolicy {
    BALANCED(30_000, 25, 75_000),
    SAVER(90_000, 75, 240_000),
    PRECISE(12_000, 12, 35_000);

    final long interval;
    final float distance;
    final long maximumFixAge;

    TrackingPolicy(long interval, float distance, long maximumFixAge) {
        this.interval = interval;
        this.distance = distance;
        this.maximumFixAge = maximumFixAge;
    }

    static TrackingPolicy select(String value, boolean powerSave) {
        if (powerSave || "saver".equals(value)) return SAVER;
        return "precise".equals(value) ? PRECISE : BALANCED;
    }

    boolean shouldSend(long now, long previousTime, float moved, float accuracy, float previousAccuracy) {
        if (previousTime == 0) return true;
        // Filter jitter inside the estimate's error radius. An improved
        // fix can replace the first coarse estimate without fake movement.
        float movement = Math.max(distance, Math.min(accuracy, previousAccuracy) / 2);
        return now - previousTime >= interval &&
            (moved >= movement || accuracy <= previousAccuracy / 2 && accuracy < distance * 2);
    }
}
