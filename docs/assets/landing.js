(() => {
  'use strict';

  // Header elevation on scroll
  const header = document.getElementById('site-header');
  const onScroll = () => {
    if (header) header.classList.toggle('scrolled', window.scrollY > 12);
  };
  window.addEventListener('scroll', onScroll, { passive: true });
  onScroll();

  // Mobile navigation
  const navToggle = document.querySelector('.nav-toggle');
  const nav = document.getElementById('site-nav');
  if (navToggle && nav) {
    const closeNav = () => {
      nav.classList.remove('open');
      navToggle.setAttribute('aria-expanded', 'false');
    };
    navToggle.addEventListener('click', () => {
      const open = nav.classList.toggle('open');
      navToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    nav.querySelectorAll('a').forEach((link) => link.addEventListener('click', closeNav));
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') closeNav();
    });
  }

  // Copy buttons
  const fallbackCopy = (text) => {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
    document.body.removeChild(area);
    return ok;
  };

  document.querySelectorAll('[data-copy]').forEach((button) => {
    const original = button.textContent;
    button.addEventListener('click', async () => {
      const target = document.querySelector(button.getAttribute('data-copy'));
      if (!target) return;
      const text = target.innerText;
      let ok = false;
      if (navigator.clipboard && window.isSecureContext) {
        try {
          await navigator.clipboard.writeText(text);
          ok = true;
        } catch (_) { ok = false; }
      }
      if (!ok) ok = fallbackCopy(text);
      button.textContent = ok ? 'Скопировано' : 'Выделите вручную';
      button.classList.toggle('copied', ok);
      window.setTimeout(() => {
        button.textContent = original;
        button.classList.remove('copied');
      }, 1800);
    });
  });

  // Screenshot filters
  const filterBtns = document.querySelectorAll('.filter-btn');
  const shotGroups = document.querySelectorAll('.shots-group');
  const shotCards = document.querySelectorAll('.shot-card');
  filterBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const f = btn.getAttribute('data-filter') || 'all';
      filterBtns.forEach((b) => {
        const active = b === btn;
        b.classList.toggle('active', active);
        b.setAttribute('aria-pressed', active ? 'true' : 'false');
      });
      if (shotGroups.length) {
        shotGroups.forEach((group) => {
          group.hidden = !(f === 'all' || group.getAttribute('data-platform') === f);
        });
      } else {
        shotCards.forEach((card) => {
          const show = f === 'all' || card.getAttribute('data-platform') === f;
          card.hidden = !show;
        });
      }
    });
  });

  // Lightbox
  const lb = document.getElementById('lightbox');
  const lbImg = document.getElementById('lightbox-img');
  const lbCap = document.getElementById('lightbox-caption');
  let lastTrigger = null;

  const closeLb = () => {
    if (!lb) return;
    lb.hidden = true;
    document.body.classList.remove('lb-open');
    if (lbImg) lbImg.src = '';
    if (lastTrigger && typeof lastTrigger.focus === 'function') lastTrigger.focus();
  };

  if (lb && lbImg && lbCap) {
    document.querySelectorAll('.shot-btn[data-full]').forEach((btn) => {
      btn.addEventListener('click', () => {
        lastTrigger = btn;
        lbImg.src = btn.getAttribute('data-full');
        lbCap.textContent = btn.getAttribute('data-caption') || '';
        lb.hidden = false;
        document.body.classList.add('lb-open');
        const closeBtn = lb.querySelector('.lightbox-close');
        if (closeBtn) closeBtn.focus();
      });
    });
    lb.querySelectorAll('[data-close-lightbox]').forEach((el) => el.addEventListener('click', closeLb));
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && !lb.hidden) closeLb();
    });
  }
})();
