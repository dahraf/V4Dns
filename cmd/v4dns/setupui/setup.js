"use strict";

const form = document.querySelector("#settings");
const fields = document.querySelector("#fields");
const stateMessage = document.querySelector("#status");
const review = document.querySelector("#review");
const apply = document.querySelector("#apply");
const closeButton = document.querySelector("#close");
const token = location.hash.slice(1);
let reviewedID = "";
let version = 0;
let initialReview = false;
const names = new Map();

history.replaceState(null, "", location.pathname);

function message(text, type = "") {
  stateMessage.textContent = text;
  stateMessage.className = type ? "status " + type : "status";
  if (type === "error") stateMessage.focus();
}

async function request(path, data) {
  const headers = { Authorization: "Bearer " + token };
  const init = { headers };
  if (data !== undefined) {
    headers["Content-Type"] = "application/json";
    init.method = "POST";
    init.body = JSON.stringify(data);
  }
  const response = await fetch(path, init);
  const result = await response.json();
  if (!response.ok) throw new Error(result.error);
  return result;
}

function invalidateReview() {
  reviewedID = "";
  review.hidden = true;
}

function updateVisibility() {
  const off = form.elements.ipv6.value === "off";
  form.elements.dns_v6.disabled = off;
  form.elements.fallback_v6.disabled = off;
  document.querySelector("#fallback-fields").hidden = form.elements.fallback.value !== "custom";
  const strict = form.elements.dns_over_tls.value === "yes";
  form.elements.fallback.querySelector('[value="system"]').disabled = strict;
  if (strict && form.elements.fallback.value === "system") form.elements.fallback.value = "none";
}

function adaptEndpointNames() {
  const strict = form.elements.dns_over_tls.value === "yes";
  for (const key of ["dns_v4", "dns_v6", "fallback_v4", "fallback_v6"]) {
    const input = form.elements[key];
    input.value = input.value.split(/[,\s]+/).filter(Boolean).map(endpoint => {
      const [address, name] = endpoint.split("#");
      if (name) names.set(address, name);
      return strict && names.has(address) ? address + "#" + names.get(address) : address;
    }).join(input.tagName === "TEXTAREA" ? "\n" : ", ");
  }
}

function createOption(option) {
  const label = document.createElement("label");
  label.className = "option";
  const description = document.createElement("span");
  const title = document.createElement("code");
  title.className = "option-title";
  title.textContent = option.key;
  const help = document.createElement("span");
  help.className = "hint";
  help.textContent = option.hint;
  description.append(title, help);
  const input = document.createElement(option.choices ? "select" : "input");
  input.name = "option_" + option.key;
  input.dir = "ltr";
  input.spellcheck = false;
  if (option.choices) {
    input.add(new Option("پیش‌فرض سیستم", ""));
    for (const choice of option.choices) input.add(new Option(choice, choice));
  } else {
    input.placeholder = "پیش‌فرض سیستم";
  }
  if (version < option.min_version) {
    input.disabled = true;
    help.textContent = "از systemd " + option.min_version + " در دسترس است.";
  }
  label.append(description, input);
  return label;
}

async function initialize() {
  if (!/^[a-f0-9]{64}$/.test(token)) {
    message("برای ورود، نشانی کامل چاپ‌شده در ترمینال سرور را باز کنید.", "error");
    return;
  }
  try {
    const state = await request("/api/state");
    version = state.systemd;
    document.querySelector("#host").textContent = state.os + " · systemd " + version;
    for (const [key, value] of Object.entries(state.settings)) {
      if (key === "advanced") continue;
      const input = form.elements[key];
      input.value = input.tagName === "TEXTAREA" ? value.split(/[,\s]+/).filter(Boolean).join("\n") : value;
    }
    const options = document.querySelector("#options");
    options.replaceChildren(...state.options.map(createOption));
    for (const [key, value] of Object.entries(state.settings.advanced)) {
      const input = form.elements["option_" + key];
      if (input && !input.disabled) input.value = value;
    }
    updateVisibility();
    form.hidden = false;
    closeButton.disabled = false;
    initialReview = true;
    form.requestSubmit();
  } catch (error) {
    message(error.message, "error");
  }
}

form.addEventListener("input", () => {
  const hadReview = Boolean(reviewedID);
  invalidateReview();
  if (hadReview) message("تنظیمات تغییر کرد. برای اعمال، پیش‌نمایش تازه بگیرید.");
});
form.addEventListener("change", event => {
  if (event.target.name === "dns_over_tls") adaptEndpointNames();
  updateVisibility();
});
form.addEventListener("submit", async event => {
  event.preventDefault();
  const automatic = initialReview;
  initialReview = false;
  invalidateReview();
  stateMessage.hidden = false;
  const settings = { advanced: {} };
  for (const [key, value] of new FormData(form)) {
    if (key.startsWith("option_")) {
      if (value) settings.advanced[key.slice(7)] = value;
    } else {
      settings[key] = value;
    }
  }
  fields.disabled = true;
  closeButton.disabled = true;
  message("در حال بررسی مالک DNS و دسترسی resolverها…");
  try {
    const result = await request("/api/review", settings);
    reviewedID = result.id;
    document.querySelector("#config").textContent = result.config;
    document.querySelector("#current").textContent = result.current;
    document.querySelector("#current-details").hidden = !result.current;
    document.querySelector("#notice").textContent = result.notice || "";
    review.hidden = false;
    apply.disabled = false;
    message("بررسی اولیه کامل شد. تنظیم پیشنهادی آمادهٔ تأیید است.", "success");
    if (!automatic) {
      document.querySelector("#review-heading").focus();
      review.scrollIntoView({ block: "nearest" });
    }
  } catch (error) {
    message(error.message, "error");
  } finally {
    fields.disabled = false;
    closeButton.disabled = false;
  }
});

apply.addEventListener("click", async () => {
  if (!reviewedID) return;
  const id = reviewedID;
  reviewedID = "";
  fields.disabled = true;
  closeButton.disabled = true;
  apply.disabled = true;
  apply.textContent = "در حال اعمال…";
  message("در حال اعمال تنظیمات و بررسی DNS فعال…");
  try {
    await request("/api/apply", { id });
    review.hidden = true;
    message("تنظیمات اعمال و DNS فعال تأیید شد. برای بازیابی، در سرور v4dns rollback را اجرا کنید.", "success");
  } catch (error) {
    message(error.message, "error");
  } finally {
    fields.disabled = false;
    closeButton.disabled = false;
    apply.textContent = "تأیید و اعمال DNS";
    stateMessage.scrollIntoView({ block: "nearest" });
  }
});

closeButton.addEventListener("click", async () => {
  try {
    await request("/api/close", {});
    invalidateReview();
    form.hidden = true;
    closeButton.disabled = true;
    stateMessage.hidden = false;
    message("نشست تنظیمات بسته شد.", "success");
  } catch (error) {
    stateMessage.hidden = false;
    message(error.message, "error");
  }
});

initialize();
