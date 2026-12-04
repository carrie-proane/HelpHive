FROM node:20-slim

ENV NODE_ENV=production
ENV PORT=8080

# Tesseract is used for OCR, and these shared libs keep Puppeteer/Chromium happy
# when CSR report generation is triggered inside Cloud Run.
RUN apt-get update && apt-get install -y --no-install-recommends \
  ca-certificates \
  fonts-liberation \
  libasound2 \
  libatk-bridge2.0-0 \
  libatk1.0-0 \
  libc6 \
  libcairo2 \
  libcups2 \
  libdbus-1-3 \
  libdrm2 \
  libexpat1 \
  libfontconfig1 \
  libgbm1 \
  libglib2.0-0 \
  libgtk-3-0 \
  libnspr4 \
  libnss3 \
  libpango-1.0-0 \
  libpangocairo-1.0-0 \
  libstdc++6 \
  libx11-6 \
  libx11-xcb1 \
  libxcb1 \
  libxcomposite1 \
  libxcursor1 \
  libxdamage1 \
  libxext6 \
  libxfixes3 \
  libxi6 \
  libxrandr2 \
  libxrender1 \
  libxss1 \
  libxtst6 \
  tesseract-ocr \
  wget \
  xdg-utils \
  && rm -rf /var/lib/apt/lists/*

WORKDIR /usr/src/app/backend

COPY backend/package*.json ./
RUN npm ci --omit=dev --no-audit --no-fund

COPY backend/. ./
COPY frontend/public ../frontend/public

EXPOSE 8080

CMD ["npm", "start"]
