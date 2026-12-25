.pragma library

var E164_RE = /^\+[1-9]\d{6,14}$/;
var DTMF_RE = /^[0-9*#A-D]{1,32}$/;
var SESSION_ID_RE = /^[A-Za-z0-9][A-Za-z0-9_-]{7,99}$/;

function clean(value, maxLen) {
    if (value === null || value === undefined) return "";
    var limit = typeof maxLen === "number" && maxLen > 0 ? maxLen : 160;
    var s = String(value)
        .replace(/[\u0000-\u001F\u007F]/g, " ")
        .replace(/[<>]/g, "")
        .replace(/\s+/g, " ")
        .trim();
    if (s.length > limit) {
        return s.slice(0, limit - 1) + "\u2026";
    }
    return s;
}

function normalizeDialInput(raw) {
    if (raw === null || raw === undefined) return "";
    var trimmed = String(raw).trim();
    if (!trimmed) return "";
    var hasLeadingPlus = trimmed.charAt(0) === "+";
    var digitsOnly = trimmed.replace(/[^0-9]/g, "");
    if (!digitsOnly) return hasLeadingPlus ? "+" : "";
    return (hasLeadingPlus ? "+" : "") + digitsOnly.slice(0, 15);
}

function isValidE164(value) {
    return typeof value === "string" && E164_RE.test(value);
}

function isValidDtmf(value) {
    return typeof value === "string" && DTMF_RE.test(value);
}

function isContactQuery(raw) {
    if (typeof raw !== "string") return false;
    var t = raw.trim();
    return t.length >= 2 && /[A-Za-z]/.test(t);
}

function safeParseJson(rawText) {
    if (typeof rawText !== "string") return null;
    var trimmed = rawText.trim();
    if (!trimmed || trimmed.length > 262144) return null;
    try {
        return JSON.parse(trimmed);
    } catch (e) {
        return null;
    }
}

function parseAuthStatus(rawText) {
    var data = safeParseJson(rawText);
    if (!data || typeof data !== "object") {
        return { authenticated: false, verified: false, scopes: [] };
    }
    return {
        authenticated: data.authenticated === true,
        verified: data.verified === true,
        scopes: Array.isArray(data.scopes) ? data.scopes.map(function (s) { return clean(s, 32); }) : [],
        tokenHint: clean(data.token_hint, 32)
    };
}

function parseRatePayload(rawText) {
    var data = safeParseJson(rawText);
    if (!data || typeof data !== "object") return null;
    return {
        supported: data.supported === true,
        destination: clean(data.destination, 32),
        country: clean(data.country, 64),
        isoCode: clean(data.iso_code, 8),
        dialCode: clean(data.dial_code, 12),
        rateType: clean(data.rate_type, 24),
        rateDisplay: clean(data.rate_display, 32),
        currency: clean(data.currency, 8),
        numberType: clean(data.number_type, 24),
        reason: clean(data.reason, 120)
    };
}

function formatRateSummary(rate) {
    if (!rate) return "";
    if (!rate.supported) {
        return rate.reason || "Destination not supported";
    }
    var parts = [];
    if (rate.country) {
        parts.push(rate.dialCode ? (rate.country + " (" + rate.dialCode + ")") : rate.country);
    }
    if (rate.rateDisplay) {
        parts.push(rate.rateDisplay);
    }
    if (rate.numberType) {
        parts.push(rate.numberType);
    }
    return parts.join(" \u00b7 ");
}

function parseContactsPayload(rawText) {
    var data = safeParseJson(rawText);
    if (!data || typeof data !== "object") return [];
    var rows = Array.isArray(data.contacts) ? data.contacts : [];
    var out = [];
    for (var i = 0; i < rows.length && out.length < 5; i++) {
        var row = rows[i];
        if (!row || typeof row !== "object") continue;
        var num = clean(row.phone_number, 32);
        if (!isValidE164(num)) continue;
        out.push({
            name: clean(row.name, 64) || num,
            phoneNumber: num,
            label: clean(row.label, 48)
        });
    }
    return out;
}

function parseTargetsPayload(rawText) {
    var data = safeParseJson(rawText);
    if (!data || typeof data !== "object") return [];
    var rows = Array.isArray(data.forward_targets)
        ? data.forward_targets
        : (Array.isArray(data.targets) ? data.targets : []);
    var out = [];
    for (var i = 0; i < rows.length && out.length < 10; i++) {
        var row = rows[i];
        if (!row || typeof row !== "object") continue;
        var id = Number(row.id);
        if (!isFinite(id) || id <= 0) continue;
        var usable = row.usable !== undefined
            ? row.usable === true
            : (row.verification_status !== undefined
                ? row.verification_status === "verified"
                : (row.verified === undefined ? true : row.verified === true));
        if (!usable) continue;
        out.push({
            id: Math.floor(id),
            label: clean(row.label || row.name || row.phone_number, 64),
            phoneNumber: clean(row.phone_number, 32)
        });
    }
    return out;
}

function parseSessionPayload(rawText) {
    var data = safeParseJson(rawText);
    if (!data || typeof data !== "object") return null;
    var stateObj = (data.state && typeof data.state === "object") ? data.state : null;
    var sid = clean(data.session_id || (stateObj ? stateObj.session_id : ""), 100);
    if (!SESSION_ID_RE.test(sid)) return null;
    var phase = clean(data.status || data.phase || (stateObj ? stateObj.phase : "") || "starting", 32);
    var toNum = clean(data.intended_destination || data.to_number || (stateObj ? stateObj.to_number : ""), 32);
    var fromNum = clean(data.human_phone || data.from_number || data.caller_id || (stateObj ? stateObj.from_number : ""), 32);
    return {
        sessionId: sid,
        phase: phase,
        toNumber: toNum,
        fromNumber: fromNum,
        needsBridge: phase === "ringing_human" && isValidE164(toNum)
    };
}

function parseErrorPayload(rawText) {
    var data = safeParseJson(rawText);
    if (data && typeof data === "object" && data.message) {
        return clean(data.message, 160);
    }
    return clean(rawText, 160) || "Command failed";
}

function buildBrowserDialArgs(phoneNumber) {
    if (!isValidE164(phoneNumber)) return null;
    return ["dialhard", "link", "--open", "--json", "--", phoneNumber];
}

function buildCallbackDialArgs(phoneNumber, targetId) {
    if (!isValidE164(phoneNumber)) return null;
    var tid = Number(targetId);
    if (!isFinite(tid) || tid <= 0) return null;
    return [
        "dialhard",
        "dial",
        "--mode",
        "callback_phone",
        "--target-id",
        String(Math.floor(tid)),
        "--json",
        "--",
        phoneNumber
    ];
}

function buildRateArgs(phoneNumber) {
    if (!isValidE164(phoneNumber)) return null;
    return ["dialhard", "rate", "--json", "--", phoneNumber];
}

function buildContactSearchArgs(query) {
    var q = clean(query, 80);
    if (!q || q.length < 2) return null;
    return ["dialhard", "contacts", "search", "--limit", "5", "--json", "--", q];
}

function buildDtmfArgs(sessionId, digits) {
    if (!SESSION_ID_RE.test(String(sessionId || ""))) return null;
    if (!isValidDtmf(digits)) return null;
    return ["dialhard", "session", "dtmf", "--json", "--", String(sessionId), String(digits)];
}

function buildBridgeDestinationArgs(sessionId, phoneNumber) {
    if (!SESSION_ID_RE.test(String(sessionId || ""))) return null;
    if (!isValidE164(phoneNumber)) return null;
    return ["dialhard", "session", "add", "--role", "pstn", "--to", phoneNumber, "--json", "--", String(sessionId)];
}

function buildEndSessionArgs(sessionId) {
    if (!SESSION_ID_RE.test(String(sessionId || ""))) return null;
    return ["dialhard", "session", "end", "--json", "--", String(sessionId)];
}
