(function() {
	// ---------- Elements ----------
	const themeDropdown = document.querySelector('.theme-dropdown');
	const themeTrigger = document.querySelector('.theme-trigger');
	const themeOptions = document.querySelectorAll('.theme-option');
	const langDropdown = document.querySelector('.lang-dropdown');
	const langTrigger = document.querySelector('.lang-trigger');
	const langOptions = document.querySelectorAll('.lang-option');

	const LANG_KEY = 'zygos_lang';
	const THEME_KEY = 'zygos_theme';
	const translations = window.ZYGOS_TRANSLATIONS || {};
	const root = document.documentElement;
	const metaDescription = document.querySelector('meta[name="description"]');

	// ---------- Storage ----------
	function getStored(key, fallback) { try { return localStorage.getItem(key) || fallback; } catch (e) { return fallback; } }
	function setStored(key, val) { try { localStorage.setItem(key, val); } catch (e) {} }

	// ---------- Screenshots follow the language and the theme ----------
	const SHOTS = { overview: 'overview', queue: 'unassigned', scales: 'scales' };
	const systemDark = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

	function isDark() {
		const t = root.getAttribute('data-theme');
		return t === 'dark' || (t !== 'light' && systemDark && systemDark.matches);
	}

	function updateImages() {
		const lang = translations[root.getAttribute('lang')] && ['cs', 'en'].indexOf(root.getAttribute('lang')) !== -1 ? root.getAttribute('lang') : 'en';
		document.querySelectorAll('img[data-img]').forEach(function(img) {
			const base = SHOTS[img.getAttribute('data-img')];
			if (!base) return;
			img.setAttribute('src', 'assets/img/' + base + (isDark() ? '-dark' : '') + '-' + lang + '.webp');
		});
	}

	// ---------- Theme ----------
	function applyTheme(theme) {
		if (theme === 'auto') { root.removeAttribute('data-theme'); } else { root.setAttribute('data-theme', theme); }
		setStored(THEME_KEY, theme);
		themeOptions.forEach(function(opt) { opt.classList.toggle('active', opt.getAttribute('data-theme-value') === theme); });
		if (themeDropdown) themeDropdown.classList.remove('open');
		updateImages();
	}

	// ---------- Language: automatic from the browser, English for everything else ----------
	function resolveLang(lang) {
		if (lang === 'auto' || !translations[lang]) {
			const nav = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language];
			for (let i = 0; i < nav.length; i++) {
				const s = String(nav[i] || '').split('-')[0].toLowerCase();
				if (translations[s]) return s;
			}
			return 'en';
		}
		return lang;
	}

	function applyLang(selected) {
		const target = resolveLang(selected);
		const dict = translations[target] || {};
		root.setAttribute('lang', target);
		setStored(LANG_KEY, selected);

		document.querySelectorAll('[data-t]').forEach(function(el) {
			const key = el.getAttribute('data-t');
			if (dict[key] !== undefined) el.innerHTML = dict[key];
		});
		document.querySelectorAll('[data-t-title]').forEach(function(el) {
			const key = el.getAttribute('data-t-title');
			if (dict[key] !== undefined) { el.setAttribute('title', dict[key]); el.setAttribute('aria-label', dict[key]); }
		});
		document.querySelectorAll('[data-t-alt]').forEach(function(el) {
			const key = el.getAttribute('data-t-alt');
			if (dict[key] !== undefined) el.setAttribute('alt', dict[key]);
		});
		if (dict['meta.title']) document.title = dict['meta.title'];
		if (dict['meta.description'] && metaDescription) metaDescription.setAttribute('content', dict['meta.description']);

		langOptions.forEach(function(opt) { opt.classList.toggle('active', opt.getAttribute('data-lang-value') === selected); });
		if (langDropdown) langDropdown.classList.remove('open');
		updateImages();
	}

	// ---------- Copy buttons for code blocks ----------
	const COPY_ICON = '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>';
	const CHECK_ICON = '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>';

	function copyText(text, btn) {
		const done = function() {
			btn.classList.add('copied'); btn.innerHTML = CHECK_ICON;
			setTimeout(function() { btn.classList.remove('copied'); btn.innerHTML = COPY_ICON; }, 2000);
		};
		if (navigator.clipboard) {
			navigator.clipboard.writeText(text).then(done)['catch'](function() { fallbackCopy(text, done); });
		} else { fallbackCopy(text, done); }
	}

	function fallbackCopy(text, done) {
		const ta = document.createElement('textarea');
		ta.value = text; ta.style.position = 'fixed'; ta.style.opacity = '0';
		document.body.appendChild(ta); ta.select();
		try { document.execCommand('copy'); done(); } catch (e) {}
		document.body.removeChild(ta);
	}

	document.querySelectorAll('pre.code').forEach(function(pre) {
		const btn = document.createElement('button');
		btn.type = 'button'; btn.className = 'copy-mini'; btn.setAttribute('aria-label', 'Copy'); btn.innerHTML = COPY_ICON;
		btn.addEventListener('click', function(e) { e.stopPropagation(); copyText(pre.querySelector('code').textContent, btn); });
		pre.appendChild(btn);
	});

	// ---------- Dropdowns ----------
	function setupDropdown(trigger, dropdown) {
		if (!trigger || !dropdown) return;
		trigger.addEventListener('click', function(e) {
			e.stopPropagation();
			const wasOpen = dropdown.classList.contains('open');
			document.querySelectorAll('.lang-dropdown, .theme-dropdown').forEach(function(d) { d.classList.remove('open'); });
			if (!wasOpen) dropdown.classList.add('open');
			trigger.setAttribute('aria-expanded', String(!wasOpen));
		});
	}

	// ---------- Init ----------
	applyTheme(getStored(THEME_KEY, 'auto'));
	applyLang(getStored(LANG_KEY, 'auto'));
	setupDropdown(themeTrigger, themeDropdown);
	setupDropdown(langTrigger, langDropdown);
	themeOptions.forEach(function(opt) { opt.addEventListener('click', function() { applyTheme(opt.getAttribute('data-theme-value')); }); });
	langOptions.forEach(function(opt) { opt.addEventListener('click', function() { applyLang(opt.getAttribute('data-lang-value')); }); });
	document.addEventListener('click', function() {
		if (themeDropdown) themeDropdown.classList.remove('open');
		if (langDropdown) langDropdown.classList.remove('open');
	});
	document.addEventListener('keydown', function(e) {
		if (e.key === 'Escape') { document.querySelectorAll('.lang-dropdown, .theme-dropdown').forEach(function(d) { d.classList.remove('open'); }); }
	});
	if (systemDark && systemDark.addEventListener) systemDark.addEventListener('change', updateImages);
})();
