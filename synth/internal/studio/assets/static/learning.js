'use strict';

/* Synth Studio 学习可视化独立页：内联 SVG 图表，无外部图表库。 */

const COLORS = ['#4f8cff', '#6c5ce7', '#00b894', '#fdcb6e', '#fd79a8', '#00cec9'];

const errorBox = document.getElementById('global-error');
const demoBadge = document.getElementById('demo-badge');
const lastUpdated = document.getElementById('last-updated');
const capabilitiesList = document.getElementById('capabilities-list');
const pipelineHint = document.getElementById('pipeline-hint');
let demoSeen = false;

// 从页面中真实 <svg> 取命名空间：所有动态 SVG 节点走 createElementNS，
// 避免 createElement 落入 HTML 命名空间。不写命名空间字面量，
// 以保持内嵌资源零外链。
const SVG_NS = document.querySelector('svg').namespaceURI;

function h(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key === 'class') node.className = value;
    else if (key === 'text') node.textContent = value;
    else if (key === 'style') node.setAttribute('style', value);
    else node.setAttribute(key, String(value));
  }
  for (const child of children.flat(Infinity)) {
    if (child === null || child === undefined || child === false) continue;
    node.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
  return node;
}

function svgEl(tag, attrs) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined) continue;
    node.setAttribute(key, String(value));
  }
  return node;
}

function svgText(x, y, content, attrs) {
  const node = svgEl('text', Object.assign({ x, y, fill: '#8b97b5' }, attrs || {}));
  node.textContent = content;
  return node;
}

async function api(path) {
  const res = await fetch(path);
  if (res.headers.get('X-Data-Source') === 'demo') demoSeen = true;
  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch (_) {
      data = text;
    }
  }
  if (!res.ok) {
    const message = data && data.error ? data.error : 'HTTP ' + res.status;
    throw new Error(message);
  }
  return data;
}

function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value));
}

function pct(score) {
  return Math.round((Number(score) || 0) * 100) + '%';
}

function formatTime(value) {
  if (!value) return '-';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN');
}

function drawRadar(svg, capabilities) {
  const width = 640;
  const height = 400;
  const cx = width / 2;
  const cy = height / 2;
  const radius = 140;
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();

  if (!capabilities.length) {
    svg.append(svgText(320, 200, '暂无能力数据', { 'text-anchor': 'middle' }));
    return;
  }
  if (capabilities.length < 3) {
    svg.append(svgText(320, 200, '能力不足 3 项，无法绘制雷达图', { 'text-anchor': 'middle' }));
    return;
  }

  const n = capabilities.length;
  const angle = (i) => -Math.PI / 2 + (i * 2 * Math.PI) / n;
  const pointAt = (i, ratio) => [
    cx + Math.cos(angle(i)) * radius * ratio,
    cy + Math.sin(angle(i)) * radius * ratio,
  ];
  const fmt = (p) => p[0].toFixed(1) + ',' + p[1].toFixed(1);

  for (let ring = 1; ring <= 4; ring++) {
    svg.append(
      svgEl('polygon', {
        points: capabilities.map((_, i) => fmt(pointAt(i, ring / 4))).join(' '),
        fill: 'none',
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
  }
  for (let i = 0; i < n; i++) {
    const end = pointAt(i, 1);
    svg.append(
      svgEl('line', {
        x1: cx,
        y1: cy,
        x2: end[0].toFixed(1),
        y2: end[1].toFixed(1),
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
  }

  const dataPoints = capabilities.map((cap, i) => pointAt(i, clamp(Number(cap.score) || 0, 0, 1)));
  svg.append(
    svgEl('polygon', {
      points: dataPoints.map(fmt).join(' '),
      fill: 'rgba(79,140,255,0.22)',
      stroke: '#4f8cff',
      'stroke-width': 2,
    }),
  );
  dataPoints.forEach((p) => {
    svg.append(svgEl('circle', { cx: p[0].toFixed(1), cy: p[1].toFixed(1), r: 3.5, fill: '#9dc0ff' }));
  });
}

function drawGrowth(svg, history) {
  const width = 640;
  const height = 400;
  const pad = { left: 46, right: 18, top: 20, bottom: 34 };
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();

  const series = (history || []).filter((item) => item && Array.isArray(item.history) && item.history.length);
  if (!series.length) {
    svg.append(svgText(320, 200, '暂无趋势数据', { 'text-anchor': 'middle' }));
    return;
  }

  const innerW = width - pad.left - pad.right;
  const innerH = height - pad.top - pad.bottom;
  const yOf = (score) => pad.top + (1 - clamp(Number(score) || 0, 0, 1)) * innerH;

  for (let i = 0; i <= 4; i++) {
    const value = i / 4;
    const y = yOf(value);
    svg.append(
      svgEl('line', {
        x1: pad.left,
        y1: y.toFixed(1),
        x2: width - pad.right,
        y2: y.toFixed(1),
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
    svg.append(svgText(pad.left - 8, y + 4, Math.round(value * 100) + '%', {
      'text-anchor': 'end',
      'font-size': 11,
    }));
  }

  series.forEach((item, index) => {
    const points = item.history.map((point, i) => {
      const x = pad.left + (item.history.length === 1 ? 0 : (i / (item.history.length - 1)) * innerW);
      return [x, yOf(point.score)];
    });
    const path = points
      .map((p, i) => (i === 0 ? 'M' : 'L') + p[0].toFixed(1) + ' ' + p[1].toFixed(1))
      .join(' ');
    const color = COLORS[index % COLORS.length];
    svg.append(svgEl('path', { d: path, fill: 'none', stroke: color, 'stroke-width': 2.2 }));
    points.forEach((p) => {
      svg.append(svgEl('circle', { cx: p[0].toFixed(1), cy: p[1].toFixed(1), r: 2.6, fill: color }));
    });
  });
}

function sparkline(points) {
  if (!points || points.length < 2) return null;
  const width = 130;
  const height = 32;
  const pad = 2;
  const values = points.map((p) => Number(p.score) || 0);
  const min = Math.min(...values);
  const max = Math.max(...values);
  const range = max - min || 1;
  const step = (width - pad * 2) / (values.length - 1);
  const coords = values.map((value, i) => [
    pad + i * step,
    height - pad - ((value - min) / range) * (height - pad * 2),
  ]);
  const line = coords.map((p) => p[0].toFixed(1) + ',' + p[1].toFixed(1)).join(' ');
  const up = values[values.length - 1] >= values[0];
  const svg = svgEl('svg', {
    viewBox: '0 0 ' + width + ' ' + height,
    role: 'img',
    'aria-label': up ? '能力趋势上升' : '能力趋势下降',
  });
  svg.append(
    svgEl('polyline', {
      points: line,
      fill: 'none',
      stroke: up ? '#27ae60' : '#e74c3c',
      'stroke-width': 1.5,
      'stroke-linecap': 'round',
      'stroke-linejoin': 'round',
    }),
  );
  return svg;
}

function legend(items) {
  return items.map((item) =>
    h('span', {}, h('span', { class: 'swatch', style: 'background:' + item.color }), item.label),
  );
}

function capabilityCard(cap, historyMap) {
  const score = Number(cap.score) || 0;
  const level = score < 0.5 ? 'weak' : score < 0.8 ? 'medium' : 'strong';
  const trend = historyMap[cap.name];
  return h(
    'div',
    { class: 'capability-item' },
    h(
      'div',
      { class: 'cap-header' },
      h('span', { class: 'cap-name' }, cap.name),
      h('span', { class: 'cap-score ' + level }, pct(score)),
    ),
    h('div', { class: 'progress-bar' }, h('div', { class: 'progress-fill', style: 'width:' + score * 100 + '%' })),
    h('div', { class: 'cap-meta' }, (cap.description || '') + (cap.description ? ' · ' : '') +
      '测试 ' + (cap.timesTested || 0) + ' 次 · 通过 ' + (cap.timesPassed || 0) + ' 次'),
    trend && trend.length >= 2
      ? h('div', { class: 'cap-trend' }, sparkline(trend), '近 ' + trend.length + ' 次评估趋势')
      : null,
  );
}

async function refresh() {
  demoSeen = false;
  errorBox.classList.add('hidden');
  try {
    const [stats, capabilities, history, pipeline] = await Promise.all([
      api('/api/v1/learning/stats'),
      api('/api/v1/learning/capabilities'),
      api('/api/v1/learning/capability-history'),
      api('/api/v1/learning/pipeline/stats'),
    ]);

    document.getElementById('stat-interactions').textContent = stats.totalInteractions || 0;
    document.getElementById('stat-distilled').textContent = stats.totalDistilled || 0;
    document.getElementById('stat-knowledge').textContent = stats.totalKnowledgeItems || 0;
    document.getElementById('stat-processed').textContent = pipeline.totalProcessed || 0;

    const caps = capabilities || [];
    const historyMap = {};
    for (const item of history || []) {
      if (item && item.name && Array.isArray(item.history)) historyMap[item.name] = item.history;
    }

    const radar = document.getElementById('radar-chart');
    const growth = document.getElementById('growth-chart');
    drawRadar(radar, caps);
    drawGrowth(growth, history || []);

    document.getElementById('radar-legend').replaceChildren(
      ...legend(caps.map((cap, i) => ({ color: COLORS[i % COLORS.length], label: cap.name + ' ' + pct(cap.score) }))),
    );
    document.getElementById('growth-legend').replaceChildren(
      ...legend((history || []).map((item, i) => ({ color: COLORS[i % COLORS.length], label: item.name }))),
    );

    pipelineHint.textContent =
      '管道：事实写入 ' + (pipeline.totalFactsWritten || 0) +
      ' · 模式写入 ' + (pipeline.totalPatternsWritten || 0) +
      ' · RAG 查询 ' + (pipeline.totalRAGQueries || 0) +
      ' · 上次处理 ' + formatTime(pipeline.lastProcessTime);

    const cards = caps.length
      ? caps.map((cap) => capabilityCard(cap, historyMap))
      : [h('p', { class: 'empty' }, '暂无学习数据')];
    capabilitiesList.replaceChildren(...cards);

    lastUpdated.textContent = '上次刷新：' + new Date().toLocaleTimeString('zh-CN');
  } catch (error) {
    errorBox.replaceChildren(document.createTextNode('刷新失败：' + (error && error.message ? error.message : String(error))));
    errorBox.append(
      ' ',
      h('button', { type: 'button', class: 'small', onclick: refresh }, '重试'),
    );
    errorBox.classList.remove('hidden');
  } finally {
    demoBadge.classList.toggle('hidden', !demoSeen);
  }
}

document.getElementById('refresh-btn').addEventListener('click', refresh);
refresh();
window.setInterval(refresh, 30000);
