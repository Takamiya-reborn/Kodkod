// Kodkod UI: 三个页签 + 定时刷新
const MAX_POINTS = 60;

const state = {
  readRateHistory: [],
  writeRateHistory: [],
};

function fmtRate(v) {
  if (!v) return "0.0 KB/s";
  if (v > 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + " MB/s";
  return (v / 1024).toFixed(1) + " KB/s";
}

function fmtSize(v) {
  if (!v) return "0.0 MB";
  if (v > 1024 * 1024 * 1024) return (v / 1024 / 1024 / 1024).toFixed(2) + " GB";
  return (v / 1024 / 1024).toFixed(1) + " MB";
}

function el(id) {
  return document.getElementById(id);
}

async function refreshStats() {
  try {
    const stats = await window.go.app.App.GetFlowStatistics();
    el("rate-read").textContent = fmtRate(stats.readRate);
    el("rate-write").textContent = fmtRate(stats.writeRate);
    el("total-read").textContent = fmtSize(stats.totalRead);
    el("total-write").textContent = fmtSize(stats.totalWrite);
    state.readRateHistory.push(stats.readRate);
    state.writeRateHistory.push(stats.writeRate);
    if (state.readRateHistory.length > MAX_POINTS) {
      state.readRateHistory.shift();
      state.writeRateHistory.shift();
    }
    drawChart();
  } catch (err) {
    // 忽略 UI 刷新错误
  }
}

function drawChart() {
  const canvas = el("chart");
  if (!canvas) return;
  const width = canvas.clientWidth;
  const height = canvas.clientHeight;
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext("2d");
  ctx.clearRect(0, 0, width, height);
  drawSeries(ctx, width, height, state.readRateHistory, "#4a90d9");
  drawSeries(ctx, width, height, state.writeRateHistory, "#d97b4a");
}

function drawSeries(ctx, width, height, series, color) {
  if (!series.length) return;
  let maxRate = 1024;
  for (const v of series) {
    if (v > maxRate) maxRate = v;
  }
  ctx.beginPath();
  ctx.strokeStyle = color;
  ctx.lineWidth = 1.5;
  const step = width / (MAX_POINTS - 1);
  const startIdx = MAX_POINTS - series.length;
  for (let i = 0; i < series.length; i++) {
    const x = (startIdx + i) * step;
    const y = height - (series[i] / maxRate) * (height - 10);
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
  }
  ctx.stroke();
}

function refreshLogs() {
  window.go.app.App.GetLogs().then(function (logs) {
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
  }).catch(function () {});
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
  const firstTab = document.querySelector(".tab");
  if (firstTab) firstTab.click();
  setInterval(refreshStats, 1000);
  setInterval(refreshLogs, 1000);
});

// 重新打开页面时显示窗口（可用托盘或快捷方式重新唤起）
function exitApp() {
  window.go.app.App.ExitApp();
}
