// Lightweight URL reporter & foreground pulse driver for supported wallpaper sites.
// In Safari, tabs.onUpdated/tabs.query redact tab.url until activeTab is clicked
// and MV3 service worker timers can be throttled; this script runs only on the
// already-permitted wallpaper hosts and keeps the tab's toolbar icon pulsing
// while the tab is visible on a supported collection URL.
(() => {
    let lastUrl = null;
    let isSupported = false;
    let drivePulse = false;
    let urlPollTimer = null;
    let pulseTimer = null;
    let pulseFrame = 0;

    function stopPulse() {
        if (pulseTimer) {
            clearInterval(pulseTimer);
            pulseTimer = null;
        }
        pulseFrame = 0;
    }

    function sendPulseFrame() {
        if (document.hidden || !isSupported || !drivePulse) {
            stopPulse();
            return;
        }
        pulseFrame = (pulseFrame + 1) % 2;
        try {
            chrome.runtime.sendMessage(
                { type: "PULSE_FRAME", url: window.location.href, frame: pulseFrame },
                () => {
                    void chrome.runtime.lastError;
                }
            );
        } catch (_) {
            stopPulse();
            stopPolling();
        }
    }

    function startPulse() {
        if (pulseTimer || document.hidden || !isSupported || !drivePulse) return;
        pulseFrame = 1; // background already showed frame 1 immediately on PAGE_URL
        pulseTimer = setInterval(sendPulseFrame, 500);
    }

    function reportUrl(force) {
        const current = window.location.href;
        if (!force && current === lastUrl) return;
        lastUrl = current;
        try {
            chrome.runtime.sendMessage({ type: "PAGE_URL", url: current }, (response) => {
                if (chrome.runtime.lastError) {
                    return;
                }
                isSupported = !!(response && response.supported);
                drivePulse = !!(response && response.drivePulse);
                if (isSupported && drivePulse && !document.hidden) {
                    startPulse();
                } else {
                    stopPulse();
                }
            });
        } catch (_) {
            stopPulse();
            stopPolling();
        }
    }

    function startPolling() {
        if (urlPollTimer) return;
        // Detects SPA client-side route changes (e.g. Pexels searches) from the isolated world.
        urlPollTimer = setInterval(() => {
            if (!document.hidden) {
                reportUrl(false);
            }
        }, 750);
    }

    function stopPolling() {
        if (urlPollTimer) {
            clearInterval(urlPollTimer);
            urlPollTimer = null;
        }
    }

    reportUrl(true);
    if (!document.hidden) {
        startPolling();
    }

    window.addEventListener("popstate", () => reportUrl(false));
    window.addEventListener("hashchange", () => reportUrl(false));

    document.addEventListener("visibilitychange", () => {
        if (document.hidden) {
            stopPulse();
            stopPolling();
        } else {
            reportUrl(true);
            startPolling();
        }
    });

    chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
        if (request && request.type === "REQUEST_URL") {
            sendResponse({ url: window.location.href });
        }
    });
})();
