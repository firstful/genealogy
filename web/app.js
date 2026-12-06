/**
 * Sutliff Genealogy — client-side tree renderer + detail panel.
 * Data source: GET /api/tree (SQLite-backed Go API).
 */
(function () {
  'use strict';

  const state = {
    data: null,
    selectedId: null,
    filter: '',
  };

  const $ = (id) => document.getElementById(id);

  async function init() {
    try {
      const res = await fetch('/api/tree', { headers: { 'Accept': 'application/json' } });
      if (!res.ok) throw new Error('API ' + res.status);
      state.data = await res.json();
      render();
    } catch (err) {
      console.error(err);
      showError(err);
    }
  }

  function showError(err) {
    const container = $('tree-container');
    container.innerHTML = `
      <div class="loading-state">
        <p style="color:#7A5C3E; font-weight:500;">Could not load family records.</p>
        <p class="muted small">${escapeHtml(String(err.message || err))}</p>
        <p class="muted small">The database may not have been built yet. The cron job will populate it.</p>
      </div>`;
    $('meta-count').textContent = 'Offline';
  }

  function render() {
    const { people, relationships, meta } = state.data;
    const byId = new Map(people.map(p => [p.id, p]));

    // Meta / stats
    const genCount = new Set(people.map(p => p.generation).filter(g => g !== null && g !== undefined)).size;
    $('stat-people').textContent = people.length;
    $('stat-generations').textContent = genCount || '—';
    $('stat-relations').textContent = relationships.length;
    $('meta-count').textContent = people.length + ' ' + (people.length === 1 ? 'person' : 'people');
    const built = meta.built_at || meta.seed_updated_at || '';
    $('meta-updated').textContent = built ? 'Built ' + formatDate(built) : '';
    $('footer-meta').textContent = 'genealogy.ffilt.us · ' + (meta.person_count || people.length) + ' records · DB built ' + (built ? formatDate(built) : 'unknown');

    renderTree(people, relationships, byId);
    renderTable(people, relationships, byId);

    // Select root by default
    const rootId = meta.root_person_id || (people.find(p => p.generation === 0) || people[0] || {}).id;
    if (rootId && byId.has(rootId)) selectPerson(rootId);

    // Search
    $('search').addEventListener('input', (e) => {
      state.filter = e.target.value.trim().toLowerCase();
      renderTable(people, relationships, byId);
    });
  }

  function relationLabel(person, relationships) {
    if (person.generation === 0) return 'Root generation';
    if (person.generation === 1) return 'Parent';
    if (person.generation > 1) return 'Ancestor (gen ' + person.generation + ')';
    if (person.generation < 0) return 'Descendant';
    // Fallback: infer
    const asParent = relationships.some(r => r.parent_id === person.id && r.relation_type === 'parent');
    const asChild = relationships.some(r => r.child_id === person.id && r.relation_type === 'parent');
    if (asParent && !asChild) return 'Ancestor';
    if (asChild && !asParent) return 'Descendant';
    return 'Family';
  }

  function renderTable(people, relationships, byId) {
    const tbody = $('people-tbody');
    const q = state.filter;
    const rows = people
      .filter(p => !q || (p.name || '').toLowerCase().includes(q) || (p.birth_place || '').toLowerCase().includes(q))
      .sort((a, b) => (a.generation ?? 99) - (b.generation ?? 99) || (a.birth_year ?? 9999) - (b.birth_year ?? 9999) || a.name.localeCompare(b.name));

    if (rows.length === 0) {
      tbody.innerHTML = '<tr><td colspan="5" class="muted">No matches.</td></tr>';
      return;
    }
    tbody.innerHTML = rows.map(p => {
      const rel = relationLabel(p, relationships);
      const gen = p.generation === null || p.generation === undefined ? '—' : p.generation;
      const pillClass = p.generation === 0 ? 'root' : (p.generation === 1 ? 'parent' : '');
      return `<tr data-id="${escapeAttr(p.id)}" class="${state.selectedId === p.id ? 'selected' : ''}">
        <td class="name-cell">${escapeHtml(p.name)}</td>
        <td>${p.birth_year || '—'}</td>
        <td>${escapeHtml(p.birth_place || '—')}</td>
        <td>${gen}</td>
        <td><span class="pill ${pillClass}">${escapeHtml(rel)}</span></td>
      </tr>`;
    }).join('');

    tbody.querySelectorAll('tr[data-id]').forEach(tr => {
      tr.addEventListener('click', () => selectPerson(tr.getAttribute('data-id')));
    });
  }

  function selectPerson(id) {
    state.selectedId = id;
    const { people, relationships } = state.data;
    const byId = new Map(people.map(p => [p.id, p]));
    const p = byId.get(id);
    if (!p) return;

    // Highlight in table
    document.querySelectorAll('#people-tbody tr[data-id]').forEach(tr => {
      tr.style.background = tr.getAttribute('data-id') === id ? '#FBF3EA' : '';
    });
    // Highlight in SVG
    document.querySelectorAll('.node-card').forEach(g => {
      g.classList.toggle('selected', g.getAttribute('data-id') === id);
    });

    $('detail-title').textContent = p.name;
    const badge = $('detail-badge');
    const rel = relationLabel(p, relationships);
    badge.textContent = rel;
    badge.style.display = 'inline-block';

    const parents = relationships
      .filter(r => r.child_id === p.id && r.relation_type === 'parent')
      .map(r => byId.get(r.parent_id)).filter(Boolean);
    const children = relationships
      .filter(r => r.parent_id === p.id && r.relation_type === 'parent')
      .map(r => byId.get(r.child_id)).filter(Boolean);
    const spouses = relationships
      .filter(r => r.relation_type === 'spouse' && (r.parent_id === p.id || r.child_id === p.id))
      .map(r => byId.get(r.parent_id === p.id ? r.child_id : r.parent_id)).filter(Boolean);

    const years = formatYears(p);
    const place = [p.birth_place, p.death_place].filter(Boolean).join(' · ') || '—';

    $('detail-body').innerHTML = `
      <p class="detail-sub">${escapeHtml(years)}${p.birth_place ? ' · ' + escapeHtml(p.birth_place) : ''}</p>
      <div class="detail-grid">
        <div class="detail-label">Full name</div><div class="detail-value">${escapeHtml(p.name)}</div>
        <div class="detail-label">Born</div><div class="detail-value">${escapeHtml(p.birth_year ? String(p.birth_year) : 'Unknown')}${p.birth_place ? ' — ' + escapeHtml(p.birth_place) : ''}</div>
        <div class="detail-label">Generation</div><div class="detail-value">${p.generation === null || p.generation === undefined ? 'Unknown' : escapeHtml(String(p.generation))}${p.generation === 0 ? ' (root)' : ''}</div>
        <div class="detail-label">Gender</div><div class="detail-value">${escapeHtml(p.gender === 'M' ? 'Male' : p.gender === 'F' ? 'Female' : (p.gender || 'Unknown'))}</div>
      </div>
      ${p.bio ? `<div class="detail-section-title">Notes</div><p style="margin:0 0 8px; font-size:14px; color:#4A4742; line-height:1.75;">${escapeHtml(p.bio)}</p>` : ''}

      <div class="detail-section-title">Relationships</div>
      <ul class="detail-list">
        ${parents.length ? `<li><strong>Parents:</strong> ${parents.map(personLink).join(', ')}</li>` : '<li><span class="muted">Parents: not yet recorded</span></li>'}
        ${spouses.length ? `<li><strong>Spouse/Partner:</strong> ${spouses.map(personLink).join(', ')}</li>` : ''}
        ${children.length ? `<li><strong>Children:</strong> ${children.map(personLink).join(', ')}</li>` : ''}
      </ul>

      <div class="detail-section-title">Sources</div>
      ${p.sources && p.sources.length ? `
        <ul class="detail-list">
          ${p.sources.map(s => `<li class="source-item">${escapeHtml(s.citation || '')}${s.url ? ` <a href="${escapeAttr(s.url)}" target="_blank" rel="noopener noreferrer">link</a>` : ''}</li>`).join('')}
        </ul>` : '<p class="muted small">No sources recorded.</p>'}
    `;

    // Wire up person links
    $('detail-body').querySelectorAll('a[data-person-id]').forEach(a => {
      a.addEventListener('click', (e) => {
        e.preventDefault();
        selectPerson(a.getAttribute('data-person-id'));
      });
    });
  }

  function personLink(p) {
    return `<a href="#" data-person-id="${escapeAttr(p.id)}">${escapeHtml(p.name)}</a>`;
  }

  function formatYears(p) {
    const b = p.birth_year ? String(p.birth_year) : '?';
    if (p.death_year) return 'b. ' + b + ' – d. ' + p.death_year;
    if (p.birth_year) return 'b. ' + b;
    return 'Dates unknown';
  }

  function formatDate(iso) {
    try {
      const d = new Date(iso);
      if (isNaN(d.getTime())) return iso.slice(0, 10);
      return d.toLocaleDateString('en-US', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' });
    } catch { return iso; }
  }

  /* ---------- SVG tree ---------- */
  function renderTree(people, relationships, byId) {
    const container = $('tree-container');
    const width = Math.max(container.clientWidth || 1000, 900);
    const rowH = 170;
    const cardW = 240;
    const cardH = 84;
    const padX = 60;
    const padY = 50;

    // Group by generation
    const gens = new Map();
    for (const p of people) {
      const g = p.generation ?? 0;
      if (!gens.has(g)) gens.set(g, []);
      gens.get(g).push(p);
    }
    // Sort gens ascending (ancestors higher up = larger gen number at top? No: display parents above children)
    // We want generation 2 at top, generation 0 at bottom.
    const genKeys = Array.from(gens.keys()).sort((a, b) => b - a);
    for (const g of genKeys) {
      gens.get(g).sort((a, b) => (a.birth_year ?? 9999) - (b.birth_year ?? 9999) || a.name.localeCompare(b.name));
    }

    const height = padY * 2 + Math.max(genKeys.length, 1) * rowH + 40;
    const rows = new Map(); // gen -> y
    genKeys.forEach((g, i) => rows.set(g, padY + i * rowH));

    // Position nodes within each row
    const pos = new Map(); // id -> {x,y,cx,cy}
    for (const g of genKeys) {
      const arr = gens.get(g);
      const count = arr.length;
      const totalW = count * cardW + (count - 1) * 40;
      let startX = (width - totalW) / 2;
      if (startX < padX) startX = padX;
      const y = rows.get(g);
      arr.forEach((p, i) => {
        const x = startX + i * (cardW + 40);
        pos.set(p.id, { x, y, cx: x + cardW / 2, cy: y + cardH / 2, w: cardW, h: cardH });
      });
    }

    // Build SVG
    let svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img" aria-label="Sutliff family tree diagram">`;
    svg += `<defs>
      <style>
        text { font-family: 'DM Sans', -apple-system, sans-serif; }
      </style>
    </defs>`;
    svg += `<rect x="0" y="0" width="${width}" height="${height}" fill="#FBF9F6"/>`;

    // Generation labels
    for (const g of genKeys) {
      const y = rows.get(g);
      const label = g === 0 ? 'Root generation' : (g === 1 ? 'Parents' : `Generation ${g}`);
      svg += `<text class="gen-label" x="${padX}" y="${y - 12}">${escapeHtml(label)}</text>`;
      svg += `<line x1="${padX}" y1="${y - 6}" x2="${width - padX}" y2="${y - 6}" stroke="#EBE6DD" stroke-width="1"/>`;
    }

    // Relationship lines
    for (const r of relationships) {
      const a = pos.get(r.parent_id);
      const b = pos.get(r.child_id);
      if (!a || !b) continue;
      if (r.relation_type === 'spouse') {
        // horizontal dashed line between spouses (same row)
        const y = a.cy;
        const x1 = a.cx < b.cx ? a.x + a.w : a.x;
        const x2 = b.cx < a.cx ? b.x + b.w : b.x;
        svg += `<line class="link-line spouse" x1="${x1}" y1="${y}" x2="${x2}" y2="${y}"/>`;
      } else {
        // parent -> child: vertical down from parent bottom, then to child top
        const x1 = a.cx;
        const y1 = a.y + a.h;
        const x2 = b.cx;
        const y2 = b.y;
        const midY = (y1 + y2) / 2;
        svg += `<path class="link-line" d="M ${x1} ${y1} L ${x1} ${midY} L ${x2} ${midY} L ${x2} ${y2}"/>`;
      }
    }

    // Nodes
    for (const p of people) {
      const n = pos.get(p.id);
      if (!n) continue;
      const isRoot = p.generation === 0 && (state.data.meta.root_person_id === p.id || p.id === 'reed-sutliff-1996');
      const years = formatYears(p);
      const place = (p.birth_place || '').replace(', USA', '');
      const truncPlace = place.length > 30 ? place.slice(0, 28) + '…' : place;
      const truncName = p.name.length > 26 ? p.name.slice(0, 24) + '…' : p.name;

      svg += `<g class="node-card ${isRoot ? 'root' : ''}" data-id="${escapeAttr(p.id)}" transform="translate(${n.x},${n.y})">`;
      svg += `<rect x="0" y="0" width="${n.w}" height="${n.h}" rx="2" ry="2"/>`;
      if (isRoot) {
        svg += `<text class="node-badge" x="14" y="18">ROOT</text>`;
        svg += `<text class="node-name" x="14" y="38">${escapeHtml(truncName)}</text>`;
      } else {
        svg += `<text class="node-name" x="14" y="26">${escapeHtml(truncName)}</text>`;
      }
      const yYears = isRoot ? 56 : 44;
      const yPlace = isRoot ? 72 : 62;
      svg += `<text class="node-years" x="14" y="${yYears}">${escapeHtml(years)}</text>`;
      svg += `<text class="node-place" x="14" y="${yPlace}">${escapeHtml(truncPlace)}</text>`;
      svg += `</g>`;
    }

    svg += `</svg>`;
    container.innerHTML = svg;

    // Click handlers
    container.querySelectorAll('.node-card').forEach(g => {
      g.addEventListener('click', () => {
        const id = g.getAttribute('data-id');
        selectPerson(id);
      });
    });
  }

  function escapeHtml(s) {
    return String(s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }
  function escapeAttr(s) { return escapeHtml(s); }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
