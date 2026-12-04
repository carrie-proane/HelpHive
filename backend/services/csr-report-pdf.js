const fs = require("fs");
const fsPromises = require("fs/promises");
const path = require("path");
const Handlebars = require("handlebars");
const puppeteer = require("puppeteer");
const PDFDocument = require("pdfkit");

const TEMPLATE_PATH = path.join(__dirname, "..", "templates", "csr-report.hbs");

async function renderCSRHtml(stats) {
  const templateSource = await fsPromises.readFile(TEMPLATE_PATH, "utf8");
  const template = Handlebars.compile(templateSource);

  return template({
    company: stats.company,
    narrative: stats.narrative,
    generatedAt: new Date().toLocaleString("en-IN"),
    metricCards: [
      {
        label: "Volunteer Hours",
        value: stats.totals.volunteerHours,
        description: "Tracked from company contributions across the selected reporting window."
      },
      {
        label: "Tasks Completed",
        value: stats.totals.tasksFunded,
        description: "Completed task flows linked to this company."
      },
      {
        label: "People Served",
        value: stats.totals.peopleServed,
        description: "Estimated direct reach based on funded completions."
      },
      {
        label: "Funds Tracked",
        value: `INR ${Number(stats.totals.funds || 0).toLocaleString("en-IN")}`,
        description: "Operational funding tied to visible field work."
      }
    ],
    monthlyHours: stats.monthlyHours,
    receiptLines: stats.receiptLines,
    categorySummary: stats.categorySummary,
    outcomeMetrics: stats.outcomeMetrics,
    frameworkAlignment: stats.frameworkAlignment,
    testimonials: stats.testimonials,
    // raw JSON used by in-template Chart.js rendering (unescaped)
    rawData: JSON.stringify({
      monthlyHours: stats.monthlyHours || [],
      categorySummary: stats.categorySummary || [],
      totals: stats.totals || {}
    })
  });
}

async function writeFallbackCSRReport(reportPath, stats) {
  await fsPromises.mkdir(path.dirname(reportPath), { recursive: true });

  const doc = new PDFDocument({ margin: 48, size: "A4" });
  const stream = fs.createWriteStream(reportPath);
  doc.pipe(stream);

  doc.fontSize(24).text(`${stats.company.name} Impact Report`);
  doc.moveDown(0.5);
  doc.fontSize(12).text(stats.narrative);
  doc.moveDown();

  const metricLines = [
    ["Volunteer Hours", stats.totals.volunteerHours],
    ["Tasks Completed", stats.totals.tasksFunded],
    ["People Served", stats.totals.peopleServed],
    ["Funds Tracked", `INR ${Number(stats.totals.funds || 0).toLocaleString("en-IN")}`]
  ];

  for (const [label, value] of metricLines) {
    doc.fontSize(14).text(`${label}: ${value}`);
    doc.moveDown(0.25);
  }

  doc.moveDown();
  doc.fontSize(16).text("Receipt Lines");
  doc.moveDown(0.25);

  for (const [index, line] of stats.receiptLines.entries()) {
    doc.fontSize(12).text(
      `${index + 1}. ${line.title} · ${line.locationName} · ${line.volunteers} volunteers`
    );
  }

  // Draw a smooth area curve for monthlyHours
  try {
    const months = Array.isArray(stats.monthlyHours) ? stats.monthlyHours : [];
    if (months.length) {
      doc.addPage({ margin: 48 });
      doc.fontSize(18).text('Volunteer hours trend', { underline: false });
      doc.moveDown(0.2);

      const margin = 48;
      const contentWidth = doc.page.width - margin * 2;
      const chartWidth = Math.min(520, contentWidth);
      const chartHeight = 160;
      const chartX = margin;
      const chartY = doc.y + 8;

      // normalize month names to 3-letter abbrev and pad sparse series (like frontend)
      const MONTH_NAMES = ["Jan","Feb","Mar","Apr","May","Jun","Jul","Aug","Sep","Oct","Nov","Dec"];
      function normalizeMonthName(raw) {
        const s = String(raw || '').trim();
        if (!s) return '';
        const abbr = s.slice(0,3);
        return abbr.charAt(0).toUpperCase() + abbr.slice(1).toLowerCase();
      }

      const lookup = {};
      months.forEach(m => {
        const name = normalizeMonthName(m.month || m.label || '');
        lookup[name] = Number(m.hours || 0);
      });

      let paddedSeries = months.map(m => ({ month: normalizeMonthName(m.month || m.label || ''), hours: Number(m.hours || 0) }));
      if (months.length > 0 && months.length < 4) {
        const first = normalizeMonthName(months[0].month || months[0].label || '');
        const last = normalizeMonthName(months[months.length - 1].month || months[months.length - 1].label || '');
        let firstIdx = MONTH_NAMES.indexOf(first);
        if (firstIdx === -1) firstIdx = 0;
        let lastIdx = MONTH_NAMES.indexOf(last);
        if (lastIdx === -1) lastIdx = firstIdx;
        const startIdx = Math.max(0, firstIdx - 2);
        const endIdx = Math.min(11, lastIdx + 2);
        paddedSeries = [];
        for (let i = startIdx; i <= endIdx; i++) {
          const mName = MONTH_NAMES[i];
          paddedSeries.push({ month: mName, hours: lookup[mName] || 0 });
        }
      }

      const values = paddedSeries.map(m => Number(m.hours || 0));
      const maxVal = Math.max(...values, 1);
      const stepX = chartWidth / Math.max(paddedSeries.length - 1, 1);
      // center chart horizontally within content width
      const chartXCentered = chartX + Math.max(0, (contentWidth - chartWidth) / 2);
      const points = paddedSeries.map((m, i) => ({
        x: chartXCentered + i * stepX,
        y: chartY + chartHeight - (Number(m.hours || 0) / maxVal) * chartHeight,
        label: String(m.month || '')
      }));

      // draw axes labels
      doc.fontSize(10).fillColor('rgba(43,43,43,0.7)');
      doc.text(`${Math.round(maxVal)} hrs`, chartXCentered, chartY - 6);
      doc.text('0 hrs', chartXCentered, chartY + chartHeight + 4);

      // draw grid lines
      doc.save();
      doc.lineWidth(0.5).strokeColor('rgba(43,43,43,0.06)');
      const gridSteps = 4;
      for (let i = 0; i <= gridSteps; i++) {
        const y = chartY + (chartHeight / gridSteps) * i;
        doc.moveTo(chartXCentered, y).lineTo(chartXCentered + chartWidth, y).stroke();
      }
      doc.restore();

      // build smooth path using cubic Bezier through midpoint control points
      doc.save();
      // area fill path
      doc.moveTo(points[0].x, points[0].y);
      for (let i = 0; i < points.length - 1; i++) {
        const p0 = points[i];
        const p1 = points[i + 1];
        const midX = (p0.x + p1.x) / 2;
        doc.bezierCurveTo(midX, p0.y, midX, p1.y, p1.x, p1.y);
      }
      // close path to baseline
      doc.lineTo(points[points.length - 1].x, chartY + chartHeight);
      doc.lineTo(points[0].x, chartY + chartHeight);
      doc.closePath();
      // fill area with translucent coral
      doc.fillColor('#e07a6a').opacity(0.12).fill();
      doc.opacity(1);

      // stroke the curve path again for border
      doc.moveTo(points[0].x, points[0].y);
      for (let i = 0; i < points.length - 1; i++) {
        const p0 = points[i];
        const p1 = points[i + 1];
        const midX = (p0.x + p1.x) / 2;
        doc.bezierCurveTo(midX, p0.y, midX, p1.y, p1.x, p1.y);
      }
      doc.lineWidth(2.5).strokeColor('#b85f54').stroke();

      // draw point markers
      for (const p of points) {
        doc.circle(p.x, p.y, 5).fillColor('#ffffff').fill();
        doc.circle(p.x, p.y, 3).fillColor('#e07a6a').fill();
      }

      // draw month labels
      doc.fontSize(10).fillColor('rgba(43,43,43,0.72)');
      for (const p of points) {
        doc.text(p.label, p.x - 14, chartY + chartHeight + 6, { width: 28, align: 'center' });
      }

      doc.restore();

      doc.moveDown(10);
    }
  } catch (err) {
    console.warn('Failed to draw fallback curve in PDF:', err.message || err);
  }

  doc.end();
  await new Promise((resolve, reject) => {
    stream.on("finish", resolve);
    stream.on("error", reject);
  });
}

async function writeCSRReportPdf(reportPath, stats) {
  const html = await renderCSRHtml(stats);
  try {
    const browser = await puppeteer.launch({
      headless: "new",
      args: ["--no-sandbox", "--disable-setuid-sandbox"]
    });

    try {
      const page = await browser.newPage();
      await page.setContent(html, { waitUntil: "networkidle0" });
      // Wait for in-page Chart.js rendering to finish (template sets window.__helphiveChartsReady)
      try {
        await page.waitForFunction('window.__helphiveChartsReady === true', { timeout: 5000 });
      } catch (err) {
        // If charts don't signal readiness, continue anyway; PDF will still be generated.
        console.warn('Charts readiness timed out, continuing to generate PDF');
      }
      await page.pdf({
        path: reportPath,
        format: "A4",
        printBackground: true,
        margin: {
          top: "18px",
          right: "18px",
          bottom: "18px",
          left: "18px"
        }
      });
    } finally {
      await browser.close();
    }
  } catch (error) {
    if (!/Could not find Chrome/i.test(error.message || "")) {
      throw error;
    }

    console.warn(
      "Puppeteer Chrome not available; generating CSR report with PDFKit fallback."
    );
    await writeFallbackCSRReport(reportPath, stats);
  }
}

module.exports = writeCSRReportPdf;
