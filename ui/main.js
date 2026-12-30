// Kodkod UI: 页签 + 定时刷新
const MAX_POINTS = 45; // 略多于窗口秒数, 保证满窗判定有余量
const WINDOW_MS = 30000;
const GRID_MS = 1000;
const HOVER_RADIUS = 20; // 悬停判定距离(px)

const state = {
  samples: [],
  hoverPoints: null, // 最近一帧曲线坐标, 供悬停检测
};

// 流量以比特展示, 字节值×8
function fmtRate(v) {
  v = (v || 0) * 8;
  if (v >= 1024 * 1024 * 1024) return (v / 1024 / 1024 / 1024).toFixed(2) + "Gbps";
  if (v >= 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + "Mbps";
  if (v >= 1024) return (v / 1024).toFixed(1) + "Kbps";
  return Math.round(v) + "bps";
}

// 坐标轴紧凑格式, 不带/s
function fmtAxisRate(v) {
  return fmtRate(v).replace("/s", "");
}

function fmtSize(v) {
  v = (v || 0) * 8;
  if (v >= 1024 * 1024 * 1024) return (v / 1024 / 1024 / 1024).toFixed(2) + "Gb";
  if (v >= 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + "Mb";
  if (v >= 1024) return (v / 1024).toFixed(2) + "Kb";
  return Math.round(v) + "b";
}

function el(id) {
  return document.getElementById(id);
}

// 采样: 每秒推样本, rAF渲染
async function refreshStats() {
  try {
    const stats = await window.go.ui.App.GetFlowStatistics();
    el("rate-read").textContent = fmtRate(stats.readRate);
    el("rate-write").textContent = fmtRate(stats.writeRate);
    el("total-read").textContent = fmtSize(stats.totalRead);
    el("total-write").textContent = fmtSize(stats.totalWrite);
    state.samples.push({
      time: Date.now(),
      readRate: stats.readRate,
      writeRate: stats.writeRate,
    });
    if (state.samples.length > MAX_POINTS) {
      state.samples.shift();
    }
  } catch (err) {
    console.error("Failed to refresh flow statistics:", err);
  }
}

function drawChart() {
  const canvas = el("chart");
  if (!canvas) return;
  const bounds = canvas.getBoundingClientRect();
  if (!bounds.width || !bounds.height) {
    state.hoverPoints = null;
    return;
  }
  const ratio = window.devicePixelRatio || 1;
  const width = bounds.width;
  const height = bounds.height;
  const pw = Math.round(width * ratio);
  const ph = Math.round(height * ratio);
  if (canvas.width !== pw || canvas.height !== ph) {
    canvas.width = pw;
    canvas.height = ph;
  }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  ctx.clearRect(0, 0, width, height);
  ctx.font = '12px "Segoe UI", Arial, sans-serif';

  const plot = {
    left: 62,
    top: 18,
    right: width - 18,
    bottom: height - 42,
  };
  const plotWidth = plot.right - plot.left;
  const plotHeight = plot.bottom - plot.top;
  if (plotWidth <= 0 || plotHeight <= 0) {
    state.hoverPoints = null;
    return;
  }

  const now = Date.now();
  const cutoff = now - WINDOW_MS;
  const visible = state.samples.filter((sample) => sample.time >= cutoff);
  // 时间原点: 满窗后锚定cutoff整轴匀速左移, 积累期锚最早样本从左往右生长, 切换点两算式连续
  const filled = state.samples.length > 0 && now - state.samples[0].time >= WINDOW_MS;
  const origin = filled ? cutoff : (visible.length ? visible[0].time : cutoff);
  const xForTime = (time) => plot.left + ((time - origin) / WINDOW_MS) * plotWidth;
  const yForRate = (rate) => plot.bottom - (rate / chartYMax) * plotHeight;

  // 量程缓动
  const latest = Math.max(900, ...state.samples.map((sample) => Math.max(sample.readRate, sample.writeRate)));
  if (!chartYMax) chartYMax = latest;
  const step = niceRateStep(latest / 9);
  const target = Math.ceil(latest / step) * step;
  chartYMax += (target - chartYMax) * 0.08;

  // 横向网格
  ctx.strokeStyle = "#e8ebf3";
  ctx.lineWidth = 1;
  ctx.fillStyle = "#98a1b3";
  ctx.textAlign = "right";
  ctx.textBaseline = "middle";
  for (let rate = 0; rate <= chartYMax; rate += step) {
    const y = yForRate(rate);
    ctx.beginPath();
    ctx.moveTo(plot.left, y);
    ctx.lineTo(plot.right, y);
    ctx.stroke();
    ctx.fillText(fmtAxisRate(rate), plot.left - 10, y);
  }

  // 纵向网格: 1秒刻度, 标签自适应抽稀
  ctx.textAlign = "center";
  ctx.textBaseline = "top";
  const labelMs = Math.ceil((64 * WINDOW_MS) / plotWidth / GRID_MS) * GRID_MS;
  for (let t = Math.ceil(origin / GRID_MS) * GRID_MS; t <= origin + WINDOW_MS; t += GRID_MS) {
    const x = xForTime(t);
    if (x < plot.left - 0.5 || x > plot.right + 0.5) continue;
    const major = t % labelMs === 0;
    ctx.strokeStyle = major ? "#dde1ec" : "#eef0f6";
    ctx.beginPath();
    ctx.moveTo(x, plot.top);
    ctx.lineTo(x, plot.bottom);
    ctx.stroke();
    if (major && t <= now) ctx.fillText(fmtTime(t), x, plot.bottom + 8);
  }

  // 末尾补当前时刻点, 平滑到右缘
  const last = visible.length ? visible[visible.length - 1] : null;
  if (last && now - last.time > 200) {
    visible.push({ time: now, readRate: last.readRate, writeRate: last.writeRate });
  }
  const points = visible.map((sample) => ({
    x: xForTime(sample.time),
    readRate: sample.readRate,
    writeRate: sample.writeRate,
  }));

  state.hoverPoints = points.length >= 2
    ? {
        write: points.map((p) => ({ x: p.x, y: yForRate(p.writeRate) })),
        read: points.map((p) => ({ x: p.x, y: yForRate(p.readRate) })),
      }
    : null;

  drawSeries(ctx, points, "writeRate", plot, yForRate, "#5b6bf0", "rgba(91,107,240,.14)");
  drawSeries(ctx, points, "readRate", plot, yForRate, "#f0475f", "rgba(240,71,95,.12)");
}

let chartYMax = 0;

function niceRateStep(value) {
  const magnitude = Math.pow(10, Math.floor(Math.log10(Math.max(value, 1))));
  const normalized = value / magnitude;
  const factor = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  return factor * magnitude;
}

function fmtTime(value) {
  return new Date(value).toLocaleTimeString("en-GB", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

function drawSeries(ctx, points, key, plot, yForRate, color, fillColor) {
  if (points.length < 2) return;

  ctx.save();
  ctx.beginPath();
  ctx.rect(plot.left, plot.top, plot.right - plot.left, plot.bottom - plot.top);
  ctx.clip();
  ctx.beginPath();
  ctx.moveTo(points[0].x, plot.bottom);
  ctx.lineTo(points[0].x, yForRate(points[0][key]));
  traceSmoothLine(ctx, points, key, yForRate);
  ctx.lineTo(points[points.length - 1].x, plot.bottom);
  ctx.closePath();
  ctx.fillStyle = fillColor;
  ctx.fill();

  ctx.beginPath();
  ctx.moveTo(points[0].x, yForRate(points[0][key]));
  traceSmoothLine(ctx, points, key, yForRate);
  ctx.strokeStyle = color;
  ctx.lineWidth = 2.5;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.stroke();

  // 末端虚线: 窗口积累中
  const lastX = points[points.length - 1].x;
  const lastY = yForRate(points[points.length - 1][key]);
  if (lastX < plot.right - 2) {
    ctx.globalAlpha = 0.35;
    ctx.setLineDash([2, 4]);
    ctx.beginPath();
    ctx.moveTo(lastX, lastY);
    ctx.lineTo(plot.right, lastY);
    ctx.stroke();
    ctx.setLineDash([]);
    ctx.globalAlpha = 1;
  }
  ctx.restore();
}

function traceSmoothLine(ctx, points, key, yForRate) {
  const pts = points.map((p) => ({ x: p.x, y: yForRate(p[key]) }));
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[Math.max(0, i - 1)];
    const p1 = pts[i];
    const p2 = pts[i + 1];
    const p3 = pts[Math.min(pts.length - 1, i + 2)];
    ctx.bezierCurveTo(
      p1.x + (p2.x - p0.x) / 6,
      p1.y + (p2.y - p0.y) / 6,
      p2.x - (p3.x - p1.x) / 6,
      p2.y - (p3.y - p1.y) / 6,
      p2.x,
      p2.y,
    );
  }
}

// 悬停图例: 贴近曲线时显示
function setupChartHover() {
  const canvas = el("chart");
  const legend = document.querySelector(".chart-legend");
  canvas.addEventListener("mousemove", function (e) {
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    const near = nearCurve(state.hoverPoints && state.hoverPoints.write, x, y) ||
      nearCurve(state.hoverPoints && state.hoverPoints.read, x, y);
    legend.classList.toggle("visible", near);
    if (near) placeLegend(legend, x, y, rect);
  });
  canvas.addEventListener("mouseleave", function () {
    legend.classList.remove("visible");
  });
}

// 图例跟随光标, 越界翻转夹边
function placeLegend(legend, x, y, rect) {
  const pad = 14;
  const w = legend.offsetWidth;
  const h = legend.offsetHeight;
  let left = x + pad;
  let top = y + pad;
  if (left + w > rect.width - 4) left = x - pad - w;
  if (top + h > rect.height - 4) top = y - pad - h;
  legend.style.left = Math.max(4, left) + "px";
  legend.style.top = Math.max(4, top) + "px";
}

// 光标x线性插值, 判垂直距离
function nearCurve(pts, x, y) {
  if (!pts || pts.length < 2) return false;
  if (x < pts[0].x || x > pts[pts.length - 1].x) return false;
  for (let i = 0; i < pts.length - 1; i++) {
    if (x >= pts[i].x && x <= pts[i + 1].x) {
      const p1 = pts[i];
      const p2 = pts[i + 1];
      const t = (x - p1.x) / (p2.x - p1.x || 1);
      const lineY = p1.y + (p2.y - p1.y) * t;
      return Math.abs(y - lineY) <= HOVER_RADIUS;
    }
  }
  return false;
}

let latestLogs = [];

function refreshLogs() {
  window.go.ui.App.GetLogs().then(function (logs) {
    if (!logs) return;
    latestLogs = logs;
    const container = el("log-list");
    // 仅当原本贴着底部时才跟随最新日志, 上翻看历史时不被打断
    const stick = container.scrollHeight - container.scrollTop - container.clientHeight < 40;
    container.innerHTML = "";
    for (const line of logs) {
      const div = document.createElement("div");
      div.className = "log-line " + (line.level === "WARNING" ? "warn" : (line.level === "ERROR" ? "error" : (line.level === "DEBUG" ? "debug" : "")));
      const time = document.createElement("span");
      time.className = "time";
      time.textContent = line.time;
      const level = document.createElement("span");
      level.className = "level";
      level.textContent = "[" + line.level + "]";
      div.appendChild(time);
      div.appendChild(level);
      div.appendChild(document.createTextNode(line.text));
      container.appendChild(div);
    }
    if (stick) container.scrollTop = container.scrollHeight;
  }).catch(function (err) {
    console.error("Failed to refresh logs:", err);
  });
}

// 日志复制: 拼成与页面一致的 "时间 [级别] 内容" 文本写入剪贴板
function copyLogs() {
  if (!latestLogs.length) return;
  const text = latestLogs.map(function (line) {
    return line.time + " [" + line.level + "] " + line.text;
  }).join("\n");
  const done = function () {
    const btn = el("copy-logs");
    btn.classList.add("copied");
    setTimeout(function () { btn.classList.remove("copied"); }, 1200);
  };
  const fallback = function () {
    const area = document.createElement("textarea");
    area.value = text;
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    try { document.execCommand("copy"); done(); } catch (err) { console.error("Failed to copy logs:", err); }
    document.body.removeChild(area);
  };
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(done, fallback);
  } else {
    fallback();
  }
}

// 日志复制按钮绑定
function setupCopyLogs() {
  el("copy-logs").addEventListener("click", copyLogs);
}

// 设置页: 只读信息+证书入口
function refreshSettings() {
  window.go.ui.App.GetSettings().then(function (s) {
    if (!s) return;
    el("setting-proxy").textContent = s.proxyAddress || "-";
    const ca = el("setting-ca");
    ca.textContent = s.caTrusted ? "已信任" : "未信任";
    ca.classList.toggle("ok", !!s.caTrusted);
    ca.classList.toggle("bad", !s.caTrusted);
    // 未信任时才显示重装按钮
    el("install-cert").classList.toggle("hidden", !!s.caTrusted);
    el("setting-domains").textContent = (s.domainCount || 0) + " 个";
    el("setting-version").textContent = s.version || "dev";
    fillDetailList("dns-detail-list", s.fallbackDns || []);
    fillDomainGroups(s.domainGroups || []);
  }).catch(function (err) {
    console.error("Failed to refresh settings:", err);
  });
}

// 环境变量入口: 打开Windows环境变量编辑器
function setupOpenEnvEditor() {
  el("open-env-editor").addEventListener("click", function () {
    window.go.ui.App.OpenEnvVarsEditor().catch(function (err) {
      console.error("Failed to open env editor:", err);
    });
  });
}

// 域名族面板: 每族一行
function fillDomainGroups(groups) {
  const detail = el("domains-detail-list");
  detail.innerHTML = "";
  groups.forEach(function (group) {
    const name = group.name !== undefined ? group.name : group.Name;
    const count = group.count !== undefined ? group.count : group.Count;
    const row = document.createElement("div");
    row.className = "group-row";
    const nameSpan = document.createElement("span");
    nameSpan.className = "group-name";
    nameSpan.textContent = name;
    const countSpan = document.createElement("span");
    countSpan.className = "group-count";
    countSpan.textContent = count + " 个";
    row.appendChild(nameSpan);
    row.appendChild(countSpan);
    detail.appendChild(row);
  });
}

// 详情面板: 逐行填充
function fillDetailList(containerId, items) {
  const detail = el(containerId);
  detail.innerHTML = "";
  (items || []).forEach(function (item, i) {
    const row = document.createElement("div");
    row.className = "detail-row";
    const idx = document.createElement("span");
    idx.className = "detail-index";
    idx.textContent = String(i + 1).padStart(2, "0");
    const val = document.createElement("span");
    val.textContent = item;
    row.appendChild(idx);
    row.appendChild(val);
    detail.appendChild(row);
  });
}

// 可展开卡片开合
function setupExpandableCard(cardId, detailId) {
  el(cardId).addEventListener("click", function () {
    const card = el(cardId);
    const detail = el(detailId);
    const open = card.classList.toggle("open");
    detail.classList.toggle("open", open);
  });
}

// Tab 切换
function setupTabs() {
  document.querySelectorAll(".tab").forEach(function (tab) {
    tab.addEventListener("click", function () {
      document.querySelectorAll(".tab").forEach(function (t) { t.classList.remove("active"); });
      document.querySelectorAll(".page").forEach(function (p) { p.classList.remove("active"); });
      tab.classList.add("active");
      const page = el("page-" + tab.dataset.tab);
      if (page) page.classList.add("active");
      if (tab.dataset.tab === "settings") refreshSettings();
    });
  });
}

window.addEventListener("load", function () {
  setupTabs();
  setupCopyLogs();
  setupRemoveCert();
  setupRemoveHosts();
  setupOpenHostsFolder();
  setupInstallCert();
  setupOpenEnvEditor();
  setupExpandableCard("setting-dns-card", "dns-detail");
  setupExpandableCard("setting-domains-card", "domains-detail");
  setupChartHover();
  const firstTab = document.querySelector(".tab");
  if (firstTab) firstTab.click();
  setInterval(refreshStats, 1000);
  setInterval(refreshLogs, 1000);
  // 连续渲染: 曲线平滑左移
  (function loop() {
    drawChart();
    requestAnimationFrame(loop);
  })();
  window.addEventListener("resize", drawChart);
});

// 删除证书: 确认后清除信任
function setupRemoveCert() {
  el("remove-cert").addEventListener("click", function () {
    if (!confirm("将删除本机信任的 Kodkod CA 证书(MITM将不可用,下次启动自动重装),是否继续?")) return;
    window.go.ui.App.RemoveCertificate().then(function () {
      refreshSettings();
    }).catch(function (err) {
      console.error("Failed to remove certificate:", err);
    });
  });
}

// 清理hosts接管: 提权清除
function setupRemoveHosts() {
  el("remove-hosts").addEventListener("click", function () {
    if (!confirm("将清除系统 hosts 中写入的域名接管块,清除后客户端接管失效(仅代理模式生效),是否继续?")) return;
    window.go.ui.App.RemoveHostsTakeover().catch(function (err) {
      console.error("Failed to remove hosts takeover:", err);
    });
  });
}

// 打开hosts位置
function setupOpenHostsFolder() {
  el("open-hosts-folder").addEventListener("click", function () {
    window.go.ui.App.OpenHostsLocation().catch(function (err) {
      console.error("Failed to open hosts location:", err);
    });
  });
}

// 重装CA: 按钮变进度条, 轮询状态
function setupInstallCert() {
  el("install-cert").addEventListener("click", function () {
    const btn = el("install-cert");
    const bar = el("install-progress");
    btn.classList.add("hidden");
    bar.classList.remove("hidden");
    const started = Date.now();
    const timer = setInterval(function () {
      window.go.ui.App.IsCATrusted().then(function (trusted) {
        if (trusted) {
          clearInterval(timer);
          bar.classList.add("hidden");
          refreshSettings();
        } else if (Date.now() - started > 45000) {
          // 超时(UAC被拒): 恢复按钮
          clearInterval(timer);
          bar.classList.add("hidden");
          btn.classList.remove("hidden");
          refreshSettings();
        }
      }).catch(function () {
        /* 静默重试 */
      });
    }, 600);
    window.go.ui.App.InstallCertificate().catch(function (err) {
      console.error("Failed to install certificate:", err);
      clearInterval(timer);
      bar.classList.add("hidden");
      btn.classList.remove("hidden");
    });
  });
}

function exitApp() {
  window.go.ui.App.ExitApp();
}
