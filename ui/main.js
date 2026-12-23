// Kodkod UI: 两个页签 + 定时刷新
const MAX_POINTS = 60;

const state = {
  samples: [],
};

function fmtRate(v) {
  if (v >= 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + "MB/s";
  if (v >= 1024) return (v / 1024).toFixed(1) + "KB/s";
  return Math.round(v || 0) + "B/s";
}

function fmtSize(v) {
  if (v >= 1024 * 1024 * 1024) return (v / 1024 / 1024 / 1024).toFixed(2) + "GB";
  if (v >= 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + "MB";
  if (v >= 1024) return (v / 1024).toFixed(2) + "KB";
  return Math.round(v || 0) + "B";
}

function el(id) {
  return document.getElementById(id);
}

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
    drawChart();
  } catch (err) {
    console.error("Failed to refresh flow statistics:", err);
  }
}

function drawChart() {
  const canvas = el("chart");
  if (!canvas) return;
  const bounds = canvas.getBoundingClientRect();
  if (!bounds.width || !bounds.height) return;
  const ratio = window.devicePixelRatio || 1;
  const width = bounds.width;
  const height = bounds.height;
  canvas.width = Math.round(width * ratio);
  canvas.height = Math.round(height * ratio);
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
  if (plotWidth <= 0 || plotHeight <= 0) return;

  const maxRate = Math.max(900, ...state.samples.map((sample) => Math.max(sample.readRate, sample.writeRate)));
  const step = niceRateStep(maxRate / 9);
  const yMax = Math.ceil(maxRate / step) * step;
  const now = Date.now();
  const firstTime = now - 60000;
  const timeRange = 60000;
  const xForTime = (time) => plot.left + ((time - firstTime) / timeRange) * plotWidth;
  const yForRate = (rate) => plot.bottom - (rate / yMax) * plotHeight;

  ctx.strokeStyle = "#e5e5e5";
  ctx.lineWidth = 1;
  ctx.fillStyle = "#111";
  ctx.textAlign = "right";
  ctx.textBaseline = "middle";
  for (let rate = 0; rate <= yMax; rate += step) {
    const y = yForRate(rate);
    ctx.beginPath();
    ctx.moveTo(plot.left, y);
    ctx.lineTo(plot.right, y);
    ctx.stroke();
    ctx.fillText(fmtRate(rate), plot.left - 10, y);
  }

  ctx.textAlign = "center";
  ctx.textBaseline = "top";
  const timeTickCount = 5;
  for (let i = 0; i < timeTickCount; i++) {
    const ratio = i / (timeTickCount - 1);
    const x = plot.left + ratio * plotWidth;
    const tickTime = firstTime + ratio * timeRange;
    ctx.beginPath();
    ctx.moveTo(x, plot.top);
    ctx.lineTo(x, plot.bottom);
    ctx.stroke();
    ctx.fillText(fmtTime(tickTime), x, plot.bottom + 8);
  }

  const samples = state.samples.map((sample) => ({
    x: xForTime(sample.time),
    readRate: sample.readRate,
    writeRate: sample.writeRate,
  }));
  drawSeries(ctx, samples, "writeRate", plot, yForRate, "#168fff", "rgba(22,143,255,.15)");
  drawSeries(ctx, samples, "readRate", plot, yForRate, "#f04f4f", "rgba(240,79,79,.14)");
}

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

function drawSeries(ctx, samples, key, plot, yForRate, color, fillColor) {
  if (samples.length < 2) return;
  const points = samples.map((sample) => ({
    x: sample.x,
    y: yForRate(sample[key]),
  }));

  ctx.save();
  ctx.beginPath();
  ctx.rect(plot.left, plot.top, plot.right - plot.left, plot.bottom - plot.top);
  ctx.clip();
  ctx.beginPath();
  ctx.moveTo(points[0].x, plot.bottom);
  ctx.lineTo(points[0].x, points[0].y);
  traceSmoothLine(ctx, points);
  ctx.lineTo(points[points.length - 1].x, plot.bottom);
  ctx.closePath();
  ctx.fillStyle = fillColor;
  ctx.fill();

  ctx.beginPath();
  ctx.moveTo(points[0].x, points[0].y);
  traceSmoothLine(ctx, points);
  ctx.strokeStyle = color;
  ctx.lineWidth = 2.5;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.stroke();
  ctx.restore();
}

function traceSmoothLine(ctx, points) {
  for (let i = 0; i < points.length - 1; i++) {
    const p0 = points[Math.max(0, i - 1)];
    const p1 = points[i];
    const p2 = points[i + 1];
    const p3 = points[Math.min(points.length - 1, i + 2)];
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

function refreshLogs() {
  window.go.ui.App.GetLogs().then(function (logs) {
    if (!logs) return;
    const container = el("log-list");
    container.innerHTML = "";
    for (const line of logs) {
      const div = document.createElement("div");
      div.className = "log-line " + (line.level === "WARNING" ? "warn" : (line.level === "ERROR" ? "error" : ""));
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
    container.scrollTop = container.scrollHeight;
  }).catch(function (err) {
    console.error("Failed to refresh logs:", err);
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
    });
  });
}

window.addEventListener("load", function () {
  setupTabs();
  setupRemoveCert();
  const firstTab = document.querySelector(".tab");
  if (firstTab) firstTab.click();
  setInterval(refreshStats, 1000);
  setInterval(refreshLogs, 1000);
  window.addEventListener("resize", drawChart);
});

// 删除证书: 确认后清除信任并退出
function setupRemoveCert() {
  el("remove-cert").addEventListener("click", function () {
    if (!confirm("将删除 Kodkod CA 证书并退出程序,是否继续?")) return;
    window.go.ui.App.RemoveCertificate().catch(function (err) {
      console.error("Failed to remove certificate:", err);
    });
  });
}

// 重新打开页面时显示窗口（可用托盘或快捷方式重新唤起）
function exitApp() {
  window.go.ui.App.ExitApp();
}
