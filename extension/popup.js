document.addEventListener('DOMContentLoaded', () => {
    const contentFoundDiv = document.getElementById('content_found');
    const noContentDiv = document.getElementById('no_content');
    const urlDisplay = document.getElementById('url_display');
    const addBtn = document.getElementById('add_btn');
    const statusDiv = document.getElementById('status');

    const errorDiv = document.getElementById('content_error');

    // Initial State: Hide everything to prevent flashing
    contentFoundDiv.classList.add('hidden');
    noContentDiv.classList.add('hidden');
    errorDiv.classList.add('hidden');

    const HEALTH_URL = 'http://127.0.0.1:49452/health';

    function applyLanguage(appLang) {
        if (appLang && appLang !== 'en') {
            fetch(`_locales/${appLang}/messages.json`)
                .then(r => r.json())
                .then(messages => {
                    document.querySelectorAll('[data-i18n]').forEach(el => {
                        const key = el.getAttribute('data-i18n');
                        if (messages[key]) {
                            el.textContent = messages[key].message;
                        }
                    });
                    window.spiceLocales = messages;
                })
                .catch(err => {
                    console.error("Failed to load local messages:", err);
                    defaultLocalize();
                });
        } else {
            defaultLocalize();
        }
    }

    // Localize UI from cached language immediately
    chrome.storage.local.get(['app_language'], (res) => {
        applyLanguage(res.app_language);
    });

    function defaultLocalize() {
        document.querySelectorAll('[data-i18n]').forEach(el => {
            const key = el.getAttribute('data-i18n');
            const message = chrome.i18n.getMessage(key);
            if (message) {
                el.textContent = message;
            }
        });
    }

    function getMsg(key) {
        if (window.spiceLocales && window.spiceLocales[key]) {
            return window.spiceLocales[key].message;
        }
        return chrome.i18n.getMessage(key);
    }

    // Check Backend directly via HTTP /health so Safari/MV3 service worker sleep or ws:// restrictions
    // never cause false "Spice Backend Not Detected" errors.
    async function checkBackendHealth() {
        const controller = new AbortController();
        const timer = setTimeout(() => controller.abort(), 2000);
        try {
            const response = await fetch(HEALTH_URL, { signal: controller.signal, cache: 'no-store' });
            if (!response.ok) {
                return null;
            }
            const data = await response.json();
            if (data && data.status === 'running') {
                return data;
            }
            return null;
        } catch (err) {
            return null;
        } finally {
            clearTimeout(timer);
        }
    }

    checkBackendHealth().then((health) => {
        if (health) {
            if (health.language) {
                chrome.storage.local.set({ "app_language": health.language });
                applyLanguage(health.language);
            } else {
                chrome.storage.local.remove("app_language");
            }
            checkSource();
        } else {
            showError();
        }
    });

    function renderSource(url) {
        if (url) {
            contentFoundDiv.classList.remove('hidden');
            noContentDiv.classList.add('hidden');
            errorDiv.classList.add('hidden');
            urlDisplay.textContent = url;

            addBtn.onclick = () => {
                addQuery(url);
            };
        } else {
            contentFoundDiv.classList.add('hidden');
            noContentDiv.classList.remove('hidden');
            errorDiv.classList.add('hidden');
        }
    }

    function checkStoredSource() {
        chrome.storage.local.get(['detected_source'], (result) => {
            renderSource(result.detected_source || null);
        });
    }

    function checkSource() {
        if (!chrome.tabs || !chrome.tabs.query) {
            checkStoredSource();
            return;
        }
        chrome.tabs.query({ active: true, currentWindow: true }, (tabs) => {
            if (chrome.runtime.lastError || !tabs || tabs.length === 0 || !tabs[0].url) {
                checkStoredSource();
                return;
            }
            const activeUrl = tabs[0].url;
            let settled = false;
            const fallbackTimer = setTimeout(() => {
                if (!settled) {
                    settled = true;
                    checkStoredSource();
                }
            }, 500);

            chrome.runtime.sendMessage({ type: "CHECK_URL", url: activeUrl, tabId: tabs[0].id }, (response) => {
                if (settled) return;
                settled = true;
                clearTimeout(fallbackTimer);
                if (chrome.runtime.lastError || !response) {
                    checkStoredSource();
                    return;
                }
                renderSource(response.supported ? response.url : null);
            });
        });
    }

    function showError() {
        contentFoundDiv.classList.add('hidden');
        noContentDiv.classList.add('hidden');
        errorDiv.classList.remove('hidden');
    }

    function addQuery(url) {
        statusDiv.textContent = getMsg("sendingToSpice");
        statusDiv.style.color = "#8D6E63"; // Reset color

        fetch('http://127.0.0.1:49452/add', {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json'
            },
            body: JSON.stringify({ url: url })
        })
            .then(response => {
                if (response.ok) {
                    statusDiv.textContent = getMsg("addedToSpice");
                    statusDiv.style.color = "green";
                    // Disable button to prevent double-click
                    addBtn.disabled = true;
                    addBtn.style.opacity = "0.5";
                } else {
                    return response.text().then(text => { throw new Error(text) });
                }
            })
            .catch(err => {
                console.error(err);
                statusDiv.textContent = getMsg("errorPrefix") + err.message;
                statusDiv.style.color = "red";
            });
    }
});
