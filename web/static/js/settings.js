// Owns the Settings workspace: connection status, dirty-state tracking,
// save/discard, scoring validation, profile/root-folder loading, import,
// restore, and section navigation. Depends on togglePassword/showNotification
// from app.js.

let baselineSnapshot = null;
let sessionTestResults = {}; // service -> 'connected' | 'failed', session-local only
let restoreFile = null;
let tmdbRequestToken = '';

const REQUIRED_PAIR = {
  radarr: ['radarr.url', 'radarr.api_key'],
  sonarr: ['sonarr.url', 'sonarr.api_key'],
  jellyseerr: ['jellyseerr.url', 'jellyseerr.api_key'],
  trakt: ['trakt.client_id', 'trakt.client_secret'],
};

const PRESETS = {
  balanced: { rating: 0.6, popularity: 0.3, recency: 0.1 },
  quality: { rating: 0.8, popularity: 0.1, recency: 0.1 },
  trending: { rating: 0.3, popularity: 0.6, recency: 0.1 },
  new: { rating: 0.4, popularity: 0.2, recency: 0.4 },
};

function escapeHTML(value) {
  const element = document.createElement('span');
  element.textContent = String(value ?? '');
  return element.innerHTML;
}

document.addEventListener('DOMContentLoaded', init);

function init() {
  const form = document.getElementById('settings-form');
  if (!form) return;

  renderServiceStatuses();
  renderModeReadiness();
  updateWeightTotal();
  renderScoringSummary();
  renderSelectionSummary();
  updateSelectionControls();
  renderLimitsSummary();
  renderRepeatSummary();
  baselineSnapshot = serializeForm(form);
  updateSelectionControls();
  updateSaveBar();

  form.addEventListener('input', onFormChange);
  form.addEventListener('change', onFormChange);

  document.addEventListener('click', handleSettingsClick);
  document.getElementById('scoring-preset')?.addEventListener('change', applyPreset);
  document.getElementById('import-form')?.addEventListener('submit', handleImport);
  document.getElementById('restore-form')?.addEventListener('submit', handleRestoreSubmit);
  document.addEventListener('keydown', handleKeydown);
  window.addEventListener('beforeunload', handleBeforeUnload);

  setupNavActiveTracking();
  // Saved options are rendered immediately; loading labels must not gate edits.
  autoLoadRadarrSonarrOptions();
}

function onFormChange(event) {
  const service = event?.target.closest('[data-service]')?.dataset.service;
  if (service) delete sessionTestResults[service];
  renderServiceStatuses();
  renderModeReadiness();
  updateWeightTotal();
  renderScoringSummary();
  renderSelectionSummary();
  updateSelectionControls();
  renderLimitsSummary();
  renderRepeatSummary();
  updateSaveBar();
}

function serializeForm(form) {
  const data = new FormData(form);
  // Unchecked checkboxes are absent from FormData entirely, so represent
  // scoring.enabled explicitly rather than relying on its presence/absence.
	const entries = [...data.entries()].filter(([key]) => key !== 'scoring.enabled' && key !== 'jobs.selection.enabled' && key !== 'letterboxd.experimental_scraping');
	entries.push(['scoring.enabled', String(document.getElementById('scoring-enabled')?.checked)]);
	entries.push(['jobs.selection.enabled', String(document.getElementById('selection-enabled')?.checked)]);
	entries.push(['letterboxd.experimental_scraping', String(document.getElementById('letterboxd-experimental-scraping')?.checked)]);
  entries.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
  return JSON.stringify(entries);
}

function isDirty() {
  const form = document.getElementById('settings-form');
  return form ? serializeForm(form) !== baselineSnapshot : false;
}

function fieldValue(form, name) {
  return String(form.elements[name]?.value || '').trim();
}

function hasCredential(form, name) {
  const removing = form.elements[`${name}.remove`]?.checked;
  return Boolean(fieldValue(form, name) || (form.elements[name]?.dataset.saved === 'true' && !removing));
}

// ---- Service status -----------------------------------------------------

function serviceState(service) {
  const form = document.getElementById('settings-form');
  const tested = sessionTestResults[service];

	if (service === 'letterboxd') {
	  return document.getElementById('letterboxd-experimental-scraping')?.checked
	    ? { state: 'needs-attention', label: 'Experimental' }
	    : { state: 'not-configured', label: 'Disabled' };
	}
  if (service === 'tmdb' || service === 'simkl' || service === 'mdblist') {
	const field = service === 'tmdb' ? 'tmdb.api_key' : service === 'simkl' ? 'simkl.client_id' : 'mdblist.api_key';
	const value = hasCredential(form, field);
    return value ? { state: 'configured', label: 'Configured' } : { state: 'not-configured', label: 'Not configured' };
  }

  const [firstKey, secondKey] = REQUIRED_PAIR[service];
  const first = fieldValue(form, firstKey);
  const second = hasCredential(form, secondKey);

  if (!first && !second) {
    return { state: 'not-configured', label: 'Not configured' };
  }
  if (!first || !second) {
    return { state: 'needs-attention', label: 'Needs attention' };
  }
  if (tested === 'connected') return { state: 'connected', label: 'Connected' };
  if (tested === 'failed') return { state: 'failed', label: 'Failed' };
  return { state: 'configured', label: 'Configured' };
}

function renderServiceStatuses() {
  document.querySelectorAll('[data-service-status]').forEach((el) => {
    const service = el.dataset.serviceStatus;
    const { state, label } = serviceState(service);
    el.dataset.state = state;
    el.replaceChildren(document.createTextNode(label));
  });
}

// ---- Delivery mode readiness ---------------------------------------------

function renderModeReadiness() {
  const direct = document.querySelector('[data-mode-readiness="direct"]');
  const jelly = document.querySelector('[data-mode-readiness="jellyseerr"]');
  if (direct) {
    const radarr = serviceState('radarr').state === 'configured' || serviceState('radarr').state === 'connected';
    const sonarr = serviceState('sonarr').state === 'configured' || serviceState('sonarr').state === 'connected';
    if (radarr && sonarr) writeReadiness(direct, 'ready', 'Ready — Radarr and Sonarr configured');
    else if (radarr) writeReadiness(direct, 'partial', 'Movies only — Sonarr missing', '#svc-sonarr');
    else if (sonarr) writeReadiness(direct, 'partial', 'Shows only — Radarr missing', '#svc-radarr');
    else writeReadiness(direct, 'blocked', 'Needs Radarr or Sonarr', '#svc-radarr');
  }
  if (jelly) {
    const ready = serviceState('jellyseerr').state === 'configured' || serviceState('jellyseerr').state === 'connected';
    if (ready) writeReadiness(jelly, 'ready', 'Ready — request server configured');
    else writeReadiness(jelly, 'blocked', 'Needs Jellyseerr / Seerr connection', '#svc-jellyseerr');
  }
}

function writeReadiness(el, state, text, anchor) {
  el.dataset.state = state;
  el.replaceChildren();
  const icon = document.createElement('i');
  icon.setAttribute('data-lucide', state === 'ready' ? 'check' : state === 'partial' ? 'alert-triangle' : 'circle-dashed');
  icon.setAttribute('aria-hidden', 'true');
  el.appendChild(icon);
  if (anchor) {
    const link = document.createElement('a');
    link.href = anchor;
    link.textContent = text;
    link.addEventListener('click', (event) => { event.stopPropagation(); openServiceRow(anchor); });
    el.appendChild(link);
  } else {
    el.appendChild(document.createTextNode(text));
  }
  window.renderLucideIcons?.(el);
}

function openServiceRow(anchor) {
  document.querySelector(anchor)?.setAttribute('open', '');
}

// ---- Scoring ---------------------------------------------------------

function weightValues() {
  return {
    rating: Number(document.getElementById('rating-weight')?.value) || 0,
    popularity: Number(document.getElementById('popularity-weight')?.value) || 0,
    recency: Number(document.getElementById('recency-weight')?.value) || 0,
  };
}

function updateWeightTotal() {
  const { rating, popularity, recency } = weightValues();
  const total = rating + popularity + recency;
  const el = document.querySelector('[data-weight-total]');
  const errorEl = document.getElementById('scoring-weight-error');
  const valid = total > 0.999 && total < 1.001;
  if (el) {
    el.dataset.state = valid ? 'valid' : 'invalid';
    el.textContent = `sum ${total.toFixed(2)}`;
  }
  if (errorEl) {
    if (valid) {
      errorEl.classList.add('hidden');
      errorEl.textContent = '';
    } else {
      errorEl.classList.remove('hidden');
      errorEl.textContent = `Weights must total 1.0 — currently ${total.toFixed(2)}.`;
    }
  }
}

function scoringWeightsValid() {
  const { rating, popularity, recency } = weightValues();
  const total = rating + popularity + recency;
  return total > 0.999 && total < 1.001;
}

function renderScoringSummary() {
  const el = document.querySelector('[data-scoring-summary]');
  if (!el) return;
  const enabled = document.getElementById('scoring-enabled')?.checked;
  if (!enabled) {
    el.textContent = 'Disabled';
    return;
  }
  const { rating, popularity, recency } = weightValues();
  el.textContent = `Enabled — ${rating.toFixed(1)}/${popularity.toFixed(1)}/${recency.toFixed(1)}`;
}

function renderSelectionSummary() {
  const el = document.querySelector('[data-selection-summary]');
  if (!el) return;
  if (!document.getElementById('selection-enabled')?.checked) {
    el.textContent = 'Disabled';
    return;
  }
  const movies = Number(document.getElementById('selection-movie-limit')?.value) || 0;
  const shows = Number(document.getElementById('selection-show-limit')?.value) || 0;
  const jobs = document.querySelectorAll('input[name="jobs.selection.members"]:checked').length;
  el.textContent = `${jobs} job${jobs === 1 ? '' : 's'} · ${movies} movie, ${shows} show slots`;
}

function updateSelectionControls() {
  const enabled = Boolean(document.getElementById('selection-enabled')?.checked);
  const dirty = isDirty();
  const controls = document.querySelectorAll('[data-selection-controls]');
  const preview = document.querySelector('[data-action="preview-selection"]');
  controls.forEach((control) => { control.disabled = !enabled; });
  if (preview) preview.disabled = !enabled || dirty;

  const status = document.getElementById('selection-preview-status');
  if (!status || status.dataset.busy === 'true') return;
  if (dirty || !enabled) status.dataset.state = '';
  if (!dirty && enabled && (status.dataset.state === 'success' || status.dataset.state === 'error')) return;
  status.textContent = !enabled
    ? 'Enable and save ranked selection to preview it.'
    : dirty
      ? 'Save changes before previewing this cycle.'
      : 'Uses saved settings and never delivers media.';
}

function renderLimitsSummary() {
  const el = document.querySelector('[data-limits-summary]');
  if (!el) return;
  const movies = Number(document.getElementById('global-limit-movies')?.value) || 0;
  const shows = Number(document.getElementById('global-limit-shows')?.value) || 0;
  if (!movies && !shows) {
    el.textContent = 'Unlimited';
    return;
  }
  const period = document.getElementById('global-period')?.selectedOptions[0]?.textContent || 'period';
  el.textContent = `${movies || 'Unlimited'} movies, ${shows || 'Unlimited'} shows per ${period.toLowerCase()}`;
}

function renderRepeatSummary() {
  const el = document.querySelector('[data-repeat-summary]');
  const select = document.getElementById('repeat-policy');
  if (el && select) el.textContent = select.selectedOptions[0]?.textContent.replace(' (recommended)', '') || '';
}

function applyPreset(event) {
  const key = event.target.value;
  const preset = PRESETS[key];
  if (!preset) return;
  document.getElementById('rating-weight').value = preset.rating;
  document.getElementById('popularity-weight').value = preset.popularity;
  document.getElementById('recency-weight').value = preset.recency;
  onFormChange();
}

// ---- Save bar ----------------------------------------------------------

function updateSaveBar() {
  const bar = document.getElementById('save-bar');
  if (!bar) return;
  bar.dataset.visible = String(isDirty());
}

function setSaveStatus(text, state) {
  const el = document.querySelector('[data-save-status]');
  if (!el) return;
  el.textContent = text;
  el.dataset.state = state || '';
}

async function saveSettings() {
  const form = document.getElementById('settings-form');
  if (!form) return;

  if (document.getElementById('scoring-enabled')?.checked && !scoringWeightsValid()) {
    setSaveStatus('Fix scoring weights before saving', 'error');
    document.querySelector('details.settings-disclosure')?.setAttribute('open', '');
    document.getElementById('rating-weight')?.focus();
    return;
  }

  const saveButton = document.getElementById('save-button');
  if (saveButton.disabled) return;
  saveButton.disabled = true;
  setSaveStatus('Saving…');

  const formData = new FormData(form);
	formData.set('scoring.enabled', document.getElementById('scoring-enabled')?.checked ? 'true' : 'false');
	formData.set('jobs.selection.enabled', document.getElementById('selection-enabled')?.checked ? 'true' : 'false');
	formData.set('letterboxd.experimental_scraping', document.getElementById('letterboxd-experimental-scraping')?.checked ? 'true' : 'false');

  const submittedSnapshot = serializeForm(form);
  try {
    const response = await fetch('/config/save', { method: 'POST', body: formData });
    const result = await response.json().catch(() => ({}));
    if (!response.ok) {
      setSaveStatus(result.error || 'Save failed', 'error');
      window.showNotification?.(result.error || 'Failed to save configuration.', 'error');
      return;
    }
    // Saved secrets: a typed value is now saved, a ticked Remove box cleared
    // one. Either way the Remove box starts unticked again, and only shows
    // while something is saved.
    form.querySelectorAll('[data-saved]').forEach((input) => {
      const remove = form.elements[`${input.name}.remove`];
      if (formData.get(input.name)) input.dataset.saved = 'true';
      else if (remove?.checked) input.dataset.saved = 'false';
      if (remove) {
        remove.checked = false;
        remove.closest('[data-remove-saved-for]').hidden = input.dataset.saved !== 'true';
      }
      const placeholder = input.dataset.saved === 'true' ? input.dataset.placeholderSaved : input.dataset.placeholderEmpty;
      if (placeholder) input.placeholder = placeholder;
    });
    baselineSnapshot = JSON.stringify(JSON.parse(submittedSnapshot).filter(([key]) => !key.endsWith('.remove')));
    updateSaveBar();
    updateSelectionControls();
    setSaveStatus('Saved', 'success');
    window.showNotification?.('Configuration saved.', 'success');
    setTimeout(() => setSaveStatus(''), 2500);
  } catch (err) {
    setSaveStatus('Network error', 'error');
    window.showNotification?.(`Failed to save configuration: ${err.message}`, 'error');
  } finally {
    saveButton.disabled = false;
  }
}

function discardChanges() {
  const form = document.getElementById('settings-form');
  if (!form || !baselineSnapshot) return;
  const original = new Map(JSON.parse(baselineSnapshot));
  [...form.elements].forEach((el) => {
    if (!el.name) return;
    if (el.type === 'checkbox') {
      el.checked = original.get(el.name) === 'true';
    } else if (el.type === 'radio') {
      el.checked = original.get(el.name) === el.value;
    } else if (original.has(el.name)) {
      el.value = original.get(el.name);
    }
  });
  onFormChange();
  setSaveStatus('');
}

// ---- Connection testing ---------------------------------------------------

const TEST_ENDPOINTS = {
	mdblist: { path: '/v1/mdblist/validate', first: 'mdblist.api_key', params: (key) => ({ api_key: key }) },
  trakt: { path: '/v1/trakt/validate', first: 'trakt.client_id', second: 'trakt.client_secret', params: (a, b) => ({ client_id: a, client_secret: b, test: 'true' }) },
  radarr: { path: '/v1/radarr/validate', first: 'radarr.url', second: 'radarr.api_key', params: (a, b) => ({ url: a, api_key: b, test: 'true' }) },
  sonarr: { path: '/v1/sonarr/validate', first: 'sonarr.url', second: 'sonarr.api_key', params: (a, b) => ({ url: a, api_key: b, test: 'true' }) },
  jellyseerr: { path: '/v1/jellyseerr/validate', first: 'jellyseerr.url', second: 'jellyseerr.api_key', params: (a, b) => ({ url: a, api_key: b, test: 'true' }) },
};

async function testConnection(service, button) {
  const config = TEST_ENDPOINTS[service];
  if (!config) return;
  const form = document.getElementById('settings-form');
  const first = fieldValue(form, config.first);
  const second = fieldValue(form, config.second);
  const resultEl = document.querySelector(`[data-test-result="${service}"]`);

  if (!hasCredential(form, config.first) || (config.second && !hasCredential(form, config.second))) {
    writeTestResult(resultEl, 'error', 'Fill in the required fields first.');
    return;
  }

  const originalText = button.textContent;
  button.disabled = true;
  button.textContent = 'Testing…';
  writeTestResult(resultEl, 'pending', 'Testing…');

  try {
    const params = config.params(first, second);
    const response = await fetch(config.path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(params),
    });
    const data = await response.json().catch(() => ({}));
    if (response.ok && (data.connected || data.message)) {
      sessionTestResults[service] = 'connected';
      writeTestResult(resultEl, 'success', data.message || 'Connected.');
    } else {
      sessionTestResults[service] = 'failed';
      writeTestResult(resultEl, 'error', data.error || 'Connection failed.');
    }
  } catch (err) {
    sessionTestResults[service] = 'failed';
    writeTestResult(resultEl, 'error', `Network error: ${err.message}`);
  } finally {
    button.disabled = false;
    button.textContent = originalText;
    renderServiceStatuses();
    renderModeReadiness();
  }
}

function writeTestResult(el, state, message) {
  if (!el) return;
  el.dataset.state = state;
  const icon = document.createElement('i');
  icon.setAttribute('data-lucide', state === 'success' ? 'check' : state === 'error' ? 'x' : 'loader-2');
  icon.setAttribute('aria-hidden', 'true');
  el.replaceChildren(icon, document.createTextNode(message));
  window.renderLucideIcons?.(el);
}

// ---- Radarr / Sonarr profile + root folder loading ------------------------

function formatBytes(bytes) {
  if (!bytes) return '0 Bytes';
  const k = 1024;
  const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return `${Math.round((bytes / Math.pow(k, i)) * 100) / 100} ${sizes[i]}`;
}

async function loadOptions(service, kind, silent) {
  const selectId = `${service}-${kind === 'profiles' ? 'quality-profile' : 'root-folder'}`;
  const select = document.getElementById(selectId);
  if (!select) return;

  const form = document.getElementById('settings-form');
  const path = kind === 'profiles' ? `/v1/${service}/quality-profiles` : `/v1/${service}/root-folders`;

  try {
    const response = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ url: fieldValue(form, `${service}.url`), api_key: fieldValue(form, `${service}.api_key`) }),
    });
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || `Could not load ${kind}`);
    const items = data.data || [];
    if (items.length === 0) {
      if (!silent) window.showNotification?.(`No ${kind} found on this server.`, 'error');
      return;
    }
    const savedValue = select.value;
    select.replaceChildren(new Option(kind === 'profiles' ? 'Select a quality profile…' : 'Select a root folder…', ''));
    items.forEach((item) => {
      const option = kind === 'profiles'
        ? new Option(item.name, String(item.id))
        : new Option(`${item.path} (${item.freeSpace ? formatBytes(item.freeSpace) : 'unknown'} free)`, item.path);
      if (savedValue && String(kind === 'profiles' ? item.id : item.path) === String(savedValue)) option.selected = true;
      select.appendChild(option);
    });
    if (savedValue && select.value !== savedValue) {
      select.add(new Option(savedValue, savedValue, false, true));
    }
    updateSaveBar();
    if (!silent) window.showNotification?.(`${kind === 'profiles' ? 'Quality profiles' : 'Root folders'} loaded.`, 'success');
  } catch (err) {
    if (!silent) window.showNotification?.(`Failed to load ${kind}: ${err.message}`, 'error');
  }
}

function autoLoadRadarrSonarrOptions() {
  const form = document.getElementById('settings-form');
  const pending = [];
  if (fieldValue(form, 'radarr.url')) {
    pending.push(loadOptions('radarr', 'profiles', true), loadOptions('radarr', 'folders', true));
  }
  if (fieldValue(form, 'sonarr.url')) {
    pending.push(loadOptions('sonarr', 'profiles', true), loadOptions('sonarr', 'folders', true));
  }
  return Promise.all(pending);
}

// ---- Import / restore ---------------------------------------------------

async function handleImport(event) {
  event.preventDefault();
  const fileInput = document.getElementById('config-file');
  const messageEl = document.getElementById('import-message');
  const button = event.target.querySelector('button[type="submit"]');
  if (!fileInput.files?.length) return showFieldMessage(messageEl, 'Select a configuration file first.');

  const formData = new FormData();
  formData.append('config', fileInput.files[0]);
  button.disabled = true;
  const originalText = button.textContent;
  button.textContent = 'Importing…';

  try {
    const response = await fetch('/config/import', { method: 'POST', body: formData });
    const result = await response.json().catch(() => ({}));
    if (response.ok) {
      window.showNotification?.(result.message || 'Configuration imported.', 'success');
      setTimeout(() => window.location.reload(), 1200);
    } else {
      showFieldMessage(messageEl, result.error || 'Failed to import configuration.');
      button.disabled = false;
      button.textContent = originalText;
    }
  } catch (err) {
    showFieldMessage(messageEl, `Network error: ${err.message}`);
    button.disabled = false;
    button.textContent = originalText;
  }
}

function showFieldMessage(el, message) {
  if (!el) return;
  el.textContent = message;
  el.classList.remove('hidden');
}

function handleRestoreSubmit(event) {
  event.preventDefault();
  const fileInput = document.getElementById('restore-file');
  const messageEl = document.getElementById('restore-message');
  if (!fileInput.files?.length) return showFieldMessage(messageEl, 'Select a backup file first.');
  restoreFile = fileInput.files[0];
  document.getElementById('restore-confirm-filename').textContent = restoreFile.name;
  window.blockbusterrDialog.open('restore-confirm', { trigger: event.submitter, onRequestClose: closeRestoreDialog });
}

function closeRestoreDialog() {
  window.blockbusterrDialog.close('restore-confirm');
  restoreFile = null;
}

async function confirmRestore() {
  const dialog = document.getElementById('restore-confirm');
  const messageEl = document.getElementById('restore-message');
  const button = dialog.querySelector('[data-action="confirm-restore"]');
  if (!restoreFile) return;

  button.disabled = true;
  const originalText = button.textContent;
  button.textContent = 'Restoring…';

  const formData = new FormData();
  formData.append('config', restoreFile);

  try {
    const response = await fetch('/config/restore', { method: 'POST', body: formData });
    const result = await response.json().catch(() => ({}));
    if (response.ok) {
      window.showNotification?.(result.message || 'Configuration restored.', 'success');
      setTimeout(() => window.location.reload(), 1200);
    } else {
      window.blockbusterrDialog.close(dialog);
      showFieldMessage(messageEl, result.error || 'Failed to restore configuration.');
    }
  } catch (err) {
    window.blockbusterrDialog.close(dialog);
    showFieldMessage(messageEl, `Network error: ${err.message}`);
  } finally {
    button.disabled = false;
    button.textContent = originalText;
    restoreFile = null;
  }
}

// ---- Navigation, keyboard, and unload guard --------------------------------

function setupNavActiveTracking() {
  const links = [...document.querySelectorAll('.settings-nav a')];
  const sections = links
    .map((link) => document.querySelector(link.getAttribute('href')))
    .filter(Boolean);
  if (!sections.length) return;

  const setActive = (id) => links.forEach((link) => link.setAttribute('aria-current', String(link.getAttribute('href') === `#${id}`)));
  const updateActiveSection = () => {
    const scrollRoot = document.scrollingElement || document.documentElement;
    if (window.scrollY > 0 && Math.ceil(window.scrollY + window.innerHeight) >= scrollRoot.scrollHeight - 2) {
      setActive(sections[sections.length - 1].id);
      return;
    }

    const marker = window.innerHeight * 0.25;
    const active = sections.reduce((current, section) => section.getBoundingClientRect().top <= marker ? section : current, sections[0]);
    setActive(active.id);
  };

  window.addEventListener('scroll', updateActiveSection, { passive: true });
  window.addEventListener('resize', updateActiveSection);
  window.addEventListener('hashchange', updateActiveSection);
  requestAnimationFrame(updateActiveSection);
}

function handleKeydown(event) {
  if ((event.key === 's' || event.key === 'S') && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    if (isDirty()) saveSettings();
    return;
  }
}

function handleBeforeUnload(event) {
  if (!isDirty()) return;
  event.preventDefault();
  event.returnValue = '';
}

// ---- Event delegation ----------------------------------------------------

function handleSettingsClick(event) {
  const target = event.target.closest('[data-action]');
  if (!target) return;
  const action = target.dataset.action;

  if (action === 'toggle-password') {
    const input = document.getElementById(target.dataset.target);
    if (input) window.togglePassword?.(target.dataset.target, target);
    return;
  }
  if (action === 'test-connection') {
    testConnection(target.dataset.service, target);
    return;
  }
  if (action === 'connect-trakt') {
    connectTraktAccount(target);
    return;
  }
  if (action === 'connect-tmdb') {
    connectTMDBAccount(target);
    return;
  }
  if (action === 'complete-tmdb') {
    completeTMDBAccount(target);
    return;
  }
  if (action === 'disconnect-account') {
    disconnectAccount(target.dataset.provider, target);
    return;
  }
  if (action === 'reload-options') {
    loadOptions(target.dataset.service, target.dataset.kind, false);
    return;
  }
  if (action === 'preview-selection') {
    previewSelection(target);
    return;
  }
  if (action === 'save') {
    saveSettings();
    return;
  }
  if (action === 'discard') {
    discardChanges();
    return;
  }
  if (action === 'cancel-restore') {
    closeRestoreDialog();
    return;
  }
  if (action === 'confirm-restore') {
    confirmRestore();
    return;
  }
}

async function previewSelection(button) {
  const status = document.getElementById('selection-preview-status');
  const panel = document.getElementById('selection-preview');
  button.disabled = true;
  status.dataset.busy = 'true';
  status.dataset.state = '';
  status.textContent = 'Fetching and evaluating participating jobs…';
  try {
    const response = await fetch('/v1/jobs/selection/preview', { method: 'POST' });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || 'Could not preview ranked selection');
    const errors = Object.entries(result.errors || {});
    const winners = [...(result.movies.winners || []), ...(result.shows.winners || [])];
    const excluded = [...(result.movies.excluded || []), ...(result.shows.excluded || [])];
    const minimums = winners.filter((winner) => winner.reason === 'minimum').length;
    const budgetExcluded = excluded.filter((candidate) => candidate.reason === 'budget').length;
    const participants = result.participants || [];
    const candidateCount = participants.reduce((total, job) => total + (job.candidates || 0), 0);
    panel.innerHTML = `<div class="selection-preview-head"><strong>Next cycle</strong><span>${result.movies.winners?.length || 0} movies · ${result.shows.winners?.length || 0} shows</span></div>
      <div class="selection-preview-jobs">${participants.map((job) => `<div><span><strong>${escapeHTML(job.name)}</strong><small>${escapeHTML(job.source)} · ${escapeHTML(job.media_type)}</small></span><span>${job.found || 0} found · ${job.candidates || 0} eligible${job.rejected ? ` · ${job.rejected} rejected` : ''}${job.already_exists ? ` · ${job.already_exists} already present` : ''}${job.repeat_blocked ? ` · ${job.repeat_blocked} repeat-blocked` : ''}${job.capped ? ` · ${job.capped} over job cap` : ''}</span></div>`).join('')}</div>
      ${winners.length ? winners.slice(0, 10).map((winner, index) => `<div class="selection-preview-row"><span>${index + 1}. ${escapeHTML(winner.candidate.title || winner.candidate.key)} <small class="selection-preview-meta">${winner.reason === 'minimum' ? 'Minimum pick' : 'Ranked pick'}</small></span><span class="selection-preview-score">${Math.round((winner.candidate.score || 0) * 100)}%</span></div>`).join('') : `<div class="selection-preview-empty">${participants.length} participating job${participants.length === 1 ? '' : 's'} produced ${candidateCount} eligible candidates. Check their rules, source connectivity, and repeat handling.</div>`}
      ${errors.length ? `<div class="selection-preview-errors">${errors.length} job${errors.length === 1 ? '' : 's'} unavailable: ${errors.map(([jobID, message]) => `${escapeHTML(jobID)} — ${escapeHTML(message)}`).join(' · ')}</div>` : ''}`;
    panel.classList.remove('hidden');
    status.dataset.state = 'success';
    status.textContent = `${participants.length} jobs · ${candidateCount} eligible · ${result.duplicates_merged || 0} duplicates merged · ${excluded.length - budgetExcluded} below cutoff · ${budgetExcluded} over global ceiling. Nothing delivered.`;
  } catch (error) {
    panel.classList.add('hidden');
    status.dataset.state = 'error';
    status.textContent = error.message;
  } finally {
    status.dataset.busy = 'false';
    button.disabled = isDirty() || !document.getElementById('selection-enabled')?.checked;
  }
}

async function connectTraktAccount(button) {
  button.disabled = true;
  try {
    const response = await fetch('/v1/auth/trakt/device', { method: 'POST' });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || 'Could not start Trakt authorization');
    const panel = document.getElementById('trakt-auth-panel');
    panel.classList.remove('hidden');
    panel.querySelector('[data-trakt-auth-url]').href = result.verification_url;
    panel.querySelector('[data-trakt-user-code]').textContent = result.user_code;
    pollTraktAccount(result.device_code, Math.max(1, result.interval), Date.now() + result.expires_in * 1000);
  } catch (error) {
    window.showNotification?.(error.message, 'error');
    button.disabled = false;
  }
}

async function pollTraktAccount(deviceCode, interval, expiresAt) {
  if (Date.now() >= expiresAt) {
    document.querySelector('[data-trakt-auth-status]').textContent = 'Authorization expired. Start again.';
    return;
  }
  const response = await fetch('/v1/auth/trakt/device/poll', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ device_code: deviceCode }) });
  if (response.ok) {
    document.querySelector('[data-trakt-auth-status]').textContent = 'Connected. Reloading…';
    window.location.reload();
    return;
  }
  if (response.status === 400) {
    window.setTimeout(() => pollTraktAccount(deviceCode, interval, expiresAt), interval * 1000);
    return;
  }
  if (response.status === 429) interval += 1;
  if (response.status === 429) {
    window.setTimeout(() => pollTraktAccount(deviceCode, interval, expiresAt), interval * 1000);
    return;
  }
  const result = await response.json().catch(() => ({}));
  document.querySelector('[data-trakt-auth-status]').textContent = result.error || 'Authorization failed. Start again.';
}

async function connectTMDBAccount(button) {
  button.disabled = true;
  try {
    const response = await fetch('/v1/auth/tmdb/start', { method: 'POST' });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || 'Could not start TMDB authorization');
    tmdbRequestToken = result.request_token;
    document.getElementById('tmdb-auth-panel').classList.remove('hidden');
    window.open(result.authorize_url, '_blank', 'noopener');
  } catch (error) {
    window.showNotification?.(error.message, 'error');
    button.disabled = false;
  }
}

async function completeTMDBAccount(button) {
  if (!tmdbRequestToken) return;
  button.disabled = true;
  try {
    const response = await fetch('/v1/auth/tmdb/complete', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ request_token: tmdbRequestToken }) });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || 'TMDB approval is not complete');
    window.location.reload();
  } catch (error) {
    window.showNotification?.(error.message, 'error');
    button.disabled = false;
  }
}

async function disconnectAccount(provider, button) {
  button.disabled = true;
  try {
    const response = await fetch(`/v1/auth/${encodeURIComponent(provider)}`, { method: 'DELETE' });
    if (!response.ok) throw new Error(`Could not disconnect ${provider}`);
    window.location.reload();
  } catch (error) {
    window.showNotification?.(error.message, 'error');
    button.disabled = false;
  }
}
