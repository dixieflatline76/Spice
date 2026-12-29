// Spice Background Service Worker (Verified Keep-Alive Version)

let socket = null;
let keepAliveInterval = null;
let animationInterval = null;
let animatingTabId = null;

const WS_URL = 'ws://127.0.0.1:49452/ws';
const HEALTH_URL = 'http://127.0.0.1:49452/health';
// Safari WebKit MV3 service workers hang WebContent on ws://127.0.0.1 sockets;
// Safari uses pure HTTP /health + /add instead (Chrome/Firefox keep live WS push).
const IS_SAFARI_EXTENSION = typeof self !== 'undefined' && self.location && self.location.protocol === 'safari-web-extension:';

// Backoff Configuration
const INITIAL_RETRY_DELAY = 1000;
const MAX_RETRY_DELAY = 10000;
const BACKOFF_FACTOR = 1.5;

let retryDelay = INITIAL_RETRY_DELAY;
let isConnected = false;
let reconnectTimer = null;

// --- Health Check & Best-Effort WebSocket Connection ---

async function checkHealth() {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 2000);
    try {
        const response = await fetch(HEALTH_URL, { signal: controller.signal, cache: 'no-store' });
        if (!response.ok) {
            return false;
        }
        const data = await response.json();
        if (data && data.status === 'running') {
            if (data.language) {
                chrome.storage.local.set({ "app_language": data.language });
            } else {
                chrome.storage.local.remove("app_language");
            }
            return true;
        }
        return false;
    } catch (err) {
        return false;
    } finally {
        clearTimeout(timer);
    }
}

async function connect() {
    if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) {
        return;
    }

    // Only log intent if backoff is significant
    if (retryDelay >= 5000) {
        console.log(`Polling Spice Backend (next retry in ${Math.round(retryDelay / 1000)}s)...`);
    } else {
        console.log('Polling Spice Backend...');
    }

    const up = await checkHealth();
    if (up) {
        console.log('Spice Backend is UP.');
        isConnected = true;
        retryDelay = INITIAL_RETRY_DELAY;
        openSocket();
    } else {
        isConnected = false;
        scheduleReconnect();
    }
}

function openSocket() {
    if (IS_SAFARI_EXTENSION) {
        return;
    }
    if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) {
        return;
    }
    try {
        socket = new WebSocket(WS_URL);
    } catch (e) {
        // Safari service workers may restrict ws:// while HTTP /health and /add still work.
        console.warn("WebSocket unavailable; continuing with HTTP health checks:", e);
        socket = null;
        return;
    }

    socket.onopen = () => {
        console.log('Connected to Spice Backend WebSocket.');
        isConnected = true;
        retryDelay = INITIAL_RETRY_DELAY;
        startKeepAlive();
    };

    socket.onmessage = (event) => {
        const msg = JSON.parse(event.data);
        handleMessage(msg);
    };

    socket.onclose = (event) => {
        if (isConnected) console.log('Spice Backend WebSocket closed. Code:', event.code);
        socket = null;
        stopKeepAlive();
        // Verify via HTTP /health before marking backend down (Safari may close ws:// on SW idle).
        checkHealth().then((up) => {
            isConnected = up;
            if (!up) {
                scheduleReconnect();
            }
        });
    };

    socket.onerror = () => {
        // Handled in onclose
    };
}

function scheduleReconnect() {
    if (reconnectTimer) return;
    reconnectTimer = setTimeout(() => {
        reconnectTimer = null;
        connect();
    }, retryDelay);
    retryDelay = Math.min(retryDelay * BACKOFF_FACTOR, MAX_RETRY_DELAY);
}

// --- Keep-Alive / Alarms ---

// Wake up every 30s to prevent Service Worker death
chrome.alarms.create('keepAlive', { periodInMinutes: 0.5 });

chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm.name === 'keepAlive') {
        // Ping socket to keep connection open
        if (socket && socket.readyState === WebSocket.OPEN) {
            socket.send(JSON.stringify({ type: 'ping' }));
        } else if (!socket && !IS_SAFARI_EXTENSION) {
            connect(); // Reconnect if somehow dead
        }
        // Re-check active tab in case Safari suspended the service worker & stopped the pulse timer.
        checkActiveTab();
    }
});

function startKeepAlive() {
    stopKeepAlive();
    // Also use JS interval as backup for active sessions
    keepAliveInterval = setInterval(() => {
        if (socket && socket.readyState === WebSocket.OPEN) {
            socket.send(JSON.stringify({ type: 'ping' }));
        }
    }, 20000);
}

function stopKeepAlive() {
    if (keepAliveInterval) clearInterval(keepAliveInterval);
    keepAliveInterval = null;
}

// --- Message Handling ---

async function handleMessage(msg) {
    if (msg.type === 'set_wallpaper') {
        console.warn("set_wallpaper command received but feature is currently PAUSED.");
    } else if (msg.type === 'set_language') {
        console.log('Language sync received from App:', msg.language);
        if (msg.language) {
            chrome.storage.local.set({ "app_language": msg.language });
        } else {
            chrome.storage.local.remove("app_language");
        }
    }
}

// --- Supported Sites & Animation ---

// REGEX_START
const SUPPORTED_PATTERNS = [
    // Wallhaven
    /^https:\/\/wallhaven\.cc\/(?:latest|toplist|hot|random|search|api\/v1\/search|api\/v1\/collections\/[a-zA-Z0-9_]+\/[0-9]+|user\/[a-zA-Z0-9_]+\/favorites\/[0-9]+|favorites\/[0-9]+)(?:\?[a-zA-Z0-9_\-.~!$&'()*+,;=:@\/?%]*|)$/,
    // Pexels
    /^https:\/\/(?:www\.|api\.)?pexels\.com\/(?:[a-z]{2}(?:-[a-zA-Z]{2,4})?\/)?(?:search\/[^\/?#]+.*|search\/?\?(?:[^#]*&)?(?:q|query)=[^&#]+.*|collections\/[^\/?#]+.*|v1\/.+)$/,
    // Wikimedia
    /^(https:\/\/commons\.wikimedia\.org\/(?:wiki\/|w\/index\.php\?)|category:|search:|file:|page:).*$/,
];
// REGEX_END

function setIconForTab(iconPath, tabId) {
    const iconPaths = { 16: iconPath, 48: iconPath, 128: iconPath };
    if (typeof tabId === 'number') {
        chrome.action.setIcon({ tabId: tabId, path: iconPaths }, () => {
            void chrome.runtime.lastError;
        });
    } else {
        chrome.action.setIcon({ path: iconPaths }, () => {
            void chrome.runtime.lastError;
        });
    }
}

function startAnimation(tabId) {
    if (IS_SAFARI_EXTENSION) {
        // On Safari, content.js drives the 500ms PULSE_FRAME heartbeat for its tabId
        // so MV3 service worker throttling never stalls the animation; paint frame 1 immediately.
        setIconForTab("icon_anim_128.png", tabId);
        return;
    }
    if (animationInterval && animatingTabId === tabId) return;
    if (animationInterval) {
        clearInterval(animationInterval);
        if (typeof animatingTabId === 'number' && animatingTabId !== tabId) {
            setIconForTab("icon_128.png", animatingTabId);
        }
    }
    animatingTabId = tabId;
    let frame = 0;
    setIconForTab("icon_anim_128.png", tabId); // Immediate
    animationInterval = setInterval(() => {
        frame = (frame + 1) % 2;
        const iconPath = frame === 0 ? "icon_128.png" : "icon_anim_128.png";
        setIconForTab(iconPath, animatingTabId);
    }, 500);
}

function stopAnimation(tabId) {
    if (animationInterval) clearInterval(animationInterval);
    animationInterval = null;
    if (typeof animatingTabId === 'number' && animatingTabId !== tabId) {
        setIconForTab("icon_128.png", animatingTabId);
    }
    animatingTabId = null;
    setIconForTab("icon_128.png", tabId);
}

function checkAndStoreUrl(url, tabId) {
    if (!url) {
        chrome.storage.local.remove("detected_source");
        stopAnimation(tabId);
        return false;
    }
    const isSupported = SUPPORTED_PATTERNS.some(regex => regex.test(url));
    if (isSupported) {
        chrome.storage.local.set({ "detected_source": url });
        startAnimation(tabId);
        return true;
    } else {
        chrome.storage.local.remove("detected_source");
        stopAnimation(tabId);
        return false;
    }
}

function probeTabUrl(tabId, knownUrl) {
    if (knownUrl) {
        checkAndStoreUrl(knownUrl, tabId);
        return;
    }
    if (typeof tabId !== 'number') {
        checkAndStoreUrl(null);
        return;
    }
    // Safari redacts tab.url in background tab events without broad "tabs" permission.
    // Query our content script (only injected on already-permitted wallpaper hosts);
    // if absent (non-supported site), lastError triggers stopAnimation().
    chrome.tabs.sendMessage(tabId, { type: "REQUEST_URL" }, (response) => {
        if (!chrome.runtime.lastError && response && response.url) {
            checkAndStoreUrl(response.url, tabId);
        } else {
            checkAndStoreUrl(null, tabId);
        }
    });
}

function checkActiveTab() {
    chrome.tabs.query({ active: true, lastFocusedWindow: true }, (tabs) => {
        if (chrome.runtime.lastError) return;
        if (tabs && tabs.length > 0) {
            probeTabUrl(tabs[0].id, tabs[0].url);
            return;
        }
        chrome.tabs.query({ active: true }, (allActive) => {
            if (chrome.runtime.lastError) return;
            if (allActive && allActive.length > 0) {
                probeTabUrl(allActive[0].id, allActive[0].url);
            }
        });
    });
}

// --- Event Listeners ---

chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
    if (!tab || !tab.active) return;
    if (changeInfo.url || changeInfo.status === 'complete') {
        probeTabUrl(tabId, changeInfo.url || tab.url);
    }
});

chrome.tabs.onActivated.addListener((activeInfo) => {
    chrome.tabs.get(activeInfo.tabId, (tab) => {
        if (chrome.runtime.lastError || !tab) return;
        probeTabUrl(tab.id, tab.url);
    });
});

chrome.windows.onFocusChanged.addListener((windowId) => {
    if (windowId === chrome.windows.WINDOW_ID_NONE) return;
    chrome.tabs.query({ active: true, windowId: windowId }, (tabs) => {
        if (chrome.runtime.lastError) return;
        if (tabs && tabs.length > 0) {
            probeTabUrl(tabs[0].id, tabs[0].url);
        }
    });
});

chrome.runtime.onStartup.addListener(() => {
    checkActiveTab();
});

chrome.runtime.onInstalled.addListener(() => {
    checkActiveTab();
});

// Communication with Popup & Content Script
chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.type === "GET_STATUS") {
        if (socket && socket.readyState === WebSocket.OPEN) {
            sendResponse({ connected: true });
            return;
        }
        checkHealth().then((up) => {
            isConnected = up;
            if (up) {
                openSocket();
            }
            sendResponse({ connected: up });
        });
        return true; // Keep message channel open for async response
    }
    if (request.type === "CHECK_URL") {
        const tabId = typeof request.tabId === 'number' ? request.tabId : undefined;
        const supported = checkAndStoreUrl(request.url, tabId);
        sendResponse({ supported: supported, url: supported ? request.url : null });
    }
    if (request.type === "PAGE_URL") {
        const tabId = sender && sender.tab ? sender.tab.id : undefined;
        const supported = checkAndStoreUrl(request.url, tabId);
        sendResponse({ supported: supported, drivePulse: IS_SAFARI_EXTENSION });
    }
    if (request.type === "PULSE_FRAME") {
        const tabId = sender && sender.tab ? sender.tab.id : undefined;
        if (typeof tabId === 'number' && request.url && SUPPORTED_PATTERNS.some(regex => regex.test(request.url))) {
            const iconPath = request.frame === 0 ? "icon_128.png" : "icon_anim_128.png";
            setIconForTab(iconPath, tabId);
        }
    }
});

// Initial Startup
connect();
checkActiveTab();
