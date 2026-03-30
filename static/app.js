const MAX_BATCH_FILES = 25;
const MAX_BATCH_BYTES = 2 * 1024 * 1024 * 1024;

const fileInput = document.getElementById("fileInput");
const folderInput = document.getElementById("folderInput");
const pickFilesButton = document.getElementById("pickFilesButton");
const pickFolderButton = document.getElementById("pickFolderButton");
const uploadButton = document.getElementById("uploadButton");
const clearSelectionButton = document.getElementById("clearSelectionButton");
const refreshHomeButton = document.getElementById("refreshHomeButton");
const refreshGalleryButton = document.getElementById("refreshGalleryButton");
const loadMoreButton = document.getElementById("loadMoreButton");
const logoutButton = document.getElementById("logoutButton");
const selectionInfo = document.getElementById("selectionInfo");
const selectionHint = document.getElementById("selectionHint");
const dropzone = document.getElementById("dropzone");
const statusMessage = document.getElementById("statusMessage");
const progressCard = document.getElementById("progressCard");
const progressLabel = document.getElementById("progressLabel");
const progressPercent = document.getElementById("progressPercent");
const progressBarFill = document.getElementById("progressBarFill");
const progressMeta = document.getElementById("progressMeta");
const uploadDirLabel = document.getElementById("uploadDir");
const publicUrlLabel = document.getElementById("publicUrl");
const protectionStatus = document.getElementById("protectionStatus");
const maxUploadSizeLabel = document.getElementById("maxUploadSize");
const fileCardTemplate = document.getElementById("fileCardTemplate");
const authSection = document.getElementById("authSection");
const workspaceSection = document.getElementById("workspaceSection");
const loginForm = document.getElementById("loginForm");
const passwordInput = document.getElementById("passwordInput");
const authMessage = document.getElementById("authMessage");
const homeLibrarySection = document.getElementById("homeLibrarySection");
const galleryLibrarySection = document.getElementById("galleryLibrarySection");
const homeLibraryInfo = document.getElementById("homeLibraryInfo");
const galleryLibraryInfo = document.getElementById("galleryLibraryInfo");
const homeFileGrid = document.getElementById("homeFileGrid");
const galleryFileGrid = document.getElementById("galleryFileGrid");
const filterButtons = Array.from(document.querySelectorAll("[data-kind]"));
const homeLink = document.getElementById("homeLink");
const galleryLink = document.getElementById("galleryLink");

const state = {
  selectedFiles: [],
  page: 1,
  pageSize: 24,
  homePreviewLimit: 6,
  hasMore: false,
  total: 0,
  protected: false,
  authenticated: true,
  uploadDir: "",
  publicURL: "",
  uploading: false,
  galleryKind: "all",
  currentView: location.pathname === "/gallery" ? "gallery" : "home",
};

pickFilesButton.addEventListener("click", () => fileInput.click());
pickFolderButton.addEventListener("click", () => folderInput.click());

fileInput.addEventListener("change", () => {
  mergeSelectedFiles(Array.from(fileInput.files));
  fileInput.value = "";
});

folderInput.addEventListener("change", () => {
  mergeSelectedFiles(Array.from(folderInput.files));
  folderInput.value = "";
});

uploadButton.addEventListener("click", () => {
  if (!state.selectedFiles.length) {
    setStatus("Сначала выберите хотя бы один файл.", "error");
    return;
  }

  uploadFiles(state.selectedFiles);
});

clearSelectionButton.addEventListener("click", () => {
  state.selectedFiles = [];
  renderSelectionInfo();
});

refreshHomeButton.addEventListener("click", () => {
  loadHomeFiles();
});

refreshGalleryButton.addEventListener("click", () => {
  loadGalleryFiles(true);
});

loadMoreButton.addEventListener("click", () => {
  loadGalleryFiles(false);
});

filterButtons.forEach((button) => {
  button.addEventListener("click", () => {
    const nextKind = button.dataset.kind || "all";
    if (state.galleryKind === nextKind) {
      return;
    }
    state.galleryKind = nextKind;
    syncFilterButtons();
    loadGalleryFiles(true);
  });
});

logoutButton.addEventListener("click", async () => {
  await fetch("/api/session", { method: "DELETE" });
  state.authenticated = false;
  showWorkspace(false);
  authSection.classList.remove("hidden");
  passwordInput.value = "";
  authMessage.className = "status";
  authMessage.textContent = "";
});

loginForm.addEventListener("submit", async (event) => {
  event.preventDefault();

  try {
    authMessage.className = "status";
    authMessage.textContent = "Проверяем пароль...";
    const response = await fetch("/api/session", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ password: passwordInput.value }),
    });

    if (!response.ok) {
      throw new Error("Пароль не подошёл.");
    }

    passwordInput.value = "";
    authMessage.className = "status";
    authMessage.textContent = "";
    await initializeApp();
  } catch (error) {
    authMessage.textContent = error.message || "Не удалось войти.";
    authMessage.className = "status error";
  }
});

["dragenter", "dragover"].forEach((eventName) => {
  dropzone.addEventListener(eventName, (event) => {
    event.preventDefault();
    dropzone.classList.add("dragover");
  });
});

["dragleave", "drop"].forEach((eventName) => {
  dropzone.addEventListener(eventName, (event) => {
    event.preventDefault();
    dropzone.classList.remove("dragover");
  });
});

dropzone.addEventListener("drop", async (event) => {
  const items = Array.from(event.dataTransfer?.items || []);
  if (items.length) {
    const droppedFiles = await filesFromItems(items);
    if (droppedFiles.length) {
      mergeSelectedFiles(droppedFiles);
      return;
    }
  }

  const files = Array.from(event.dataTransfer?.files || []);
  if (files.length) {
    mergeSelectedFiles(files);
  }
});

async function initializeApp() {
  await loadConfig();

  if (state.protected && !state.authenticated) {
    showWorkspace(false);
    authSection.classList.remove("hidden");
    logoutButton.classList.add("hidden");
    return;
  }

  authSection.classList.add("hidden");
  showWorkspace(true);
  logoutButton.classList.toggle("hidden", !state.protected);
  syncView();

  if (state.currentView === "gallery") {
    await loadGalleryFiles(true);
    return;
  }

  await loadHomeFiles();
}

async function loadConfig() {
  const response = await fetch("/api/config");
  if (!response.ok) {
    throw new Error("Не удалось получить конфигурацию.");
  }

  const payload = await response.json();
  state.protected = payload.protected;
  state.authenticated = payload.authenticated;
  state.pageSize = payload.defaultPageSize || state.pageSize;
  state.homePreviewLimit = payload.homePreviewLimit || state.homePreviewLimit;
  state.uploadDir = payload.uploadDir;
  state.publicURL = payload.publicURL;

  uploadDirLabel.textContent = payload.uploadDir;
  publicUrlLabel.textContent = payload.publicURL;
  publicUrlLabel.href = payload.publicURL;
  protectionStatus.textContent = payload.protected ? "пароль включён" : "без пароля";
  maxUploadSizeLabel.textContent = formatBytes(payload.maxUploadSize);
}

async function loadHomeFiles() {
  if (state.protected && !state.authenticated) {
    return;
  }

  try {
    homeLibraryInfo.textContent = "Загружаем последние медиа...";
    const response = await fetch(`/api/files?page=1&pageSize=${state.homePreviewLimit}`);
    if (response.status === 401) {
      state.authenticated = false;
      await initializeApp();
      return;
    }
    if (!response.ok) {
      throw new Error("Не удалось получить список файлов.");
    }

    const payload = await response.json();
    renderFiles(payload.files, homeFileGrid, true);
    homeLibraryInfo.textContent = payload.total
      ? `Показаны последние ${payload.files.length} из ${payload.total} файлов.`
      : "Папка пока пустая. Первая загрузка появится здесь.";
  } catch (error) {
    homeLibraryInfo.textContent = error.message || "Ошибка при загрузке последних медиа.";
  }
}

async function loadGalleryFiles(reset) {
  if (state.protected && !state.authenticated) {
    return;
  }

  if (reset) {
    state.page = 1;
    state.hasMore = false;
    state.total = 0;
    galleryFileGrid.innerHTML = "";
  }

  try {
    galleryLibraryInfo.textContent = "Загружаем медиатеку...";
    loadMoreButton.disabled = true;

    const params = new URLSearchParams({
      page: String(state.page),
      pageSize: String(state.pageSize),
    });
    if (state.galleryKind !== "all") {
      params.set("kind", state.galleryKind);
    }

    const response = await fetch(`/api/files?${params.toString()}`);
    if (response.status === 401) {
      state.authenticated = false;
      await initializeApp();
      return;
    }
    if (!response.ok) {
      throw new Error("Не удалось получить список файлов.");
    }

    const payload = await response.json();
    state.hasMore = payload.hasMore;
    state.total = payload.total;
    renderFiles(payload.files, galleryFileGrid, reset);

    galleryLibraryInfo.textContent = payload.total
      ? `Найдено ${payload.total} файлов${state.galleryKind !== "all" ? ` по фильтру ${filterLabel(state.galleryKind)}` : ""}.`
      : "По текущему фильтру файлов пока нет.";

    loadMoreButton.classList.toggle("hidden", !payload.hasMore);
    loadMoreButton.disabled = false;
    if (payload.hasMore) {
      state.page += 1;
    }
  } catch (error) {
    galleryLibraryInfo.textContent = error.message || "Ошибка при загрузке медиатеки.";
    loadMoreButton.classList.add("hidden");
  }
}

function syncView() {
  const isGallery = state.currentView === "gallery";
  homeLibrarySection.classList.toggle("hidden", isGallery);
  galleryLibrarySection.classList.toggle("hidden", !isGallery);
  homeLink.classList.toggle("active", !isGallery);
  galleryLink.classList.toggle("active", isGallery);
  syncFilterButtons();
}

function syncFilterButtons() {
  filterButtons.forEach((button) => {
    button.classList.toggle("active", button.dataset.kind === state.galleryKind);
  });
}

function mergeSelectedFiles(nextFiles) {
  const map = new Map(
    state.selectedFiles.map((file) => [fileKey(file), file]),
  );

  nextFiles.forEach((file) => {
    map.set(fileKey(file), file);
  });

  state.selectedFiles = Array.from(map.values());
  renderSelectionInfo();
}

function renderSelectionInfo() {
  if (!state.selectedFiles.length) {
    selectionInfo.textContent = "Файлы не выбраны";
    selectionHint.textContent = "Если в папке есть вложенные альбомы, их структура сохранится внутри `cloud`.";
    return;
  }

  const totalSize = state.selectedFiles.reduce((sum, file) => sum + file.size, 0);
  const folders = new Set(
    state.selectedFiles
      .map((file) => relativePathOf(file))
      .filter(Boolean)
      .map((relativePath) => relativePath.split("/")[0]),
  );

  selectionInfo.textContent = `${state.selectedFiles.length} файлов · ${formatBytes(totalSize)}`;
  selectionHint.textContent = folders.size
    ? `Обнаружено корневых папок: ${folders.size}. Структура будет сохранена.`
    : "Файлы будут сохранены в корне папки cloud.";
}

async function uploadFiles(files) {
  const batches = buildBatches(files);
  const totalBytes = files.reduce((sum, file) => sum + file.size, 0);
  let uploadedBytes = 0;
  let uploadedFiles = 0;

  setBusyState(true);
  setStatus("Загрузка выполняется...", "");
  setProgress(0, "Готовим пакеты...", `Пакетов: ${batches.length}`);

  try {
    for (let index = 0; index < batches.length; index += 1) {
      const batch = batches[index];
      await uploadBatch(batch, index, batches.length, totalBytes, uploadedBytes);
      uploadedBytes += batch.bytes;
      uploadedFiles += batch.files.length;

      const percent = totalBytes ? Math.round((uploadedBytes / totalBytes) * 100) : 100;
      setProgress(
        percent,
        `Загружено ${uploadedFiles} из ${files.length} файлов`,
        `Пакет ${index + 1} из ${batches.length}`,
      );
    }

    state.selectedFiles = [];
    renderSelectionInfo();
    setStatus("Файлы успешно сохранены без изменения качества.", "success");

    if (state.currentView === "gallery") {
      await loadGalleryFiles(true);
    } else {
      await loadHomeFiles();
    }
  } catch (error) {
    setStatus(error.message || "Не удалось сохранить файлы.", "error");
  } finally {
    setBusyState(false);
  }
}

function uploadBatch(batch, batchIndex, batchCount, totalBytes, uploadedBytes) {
  return new Promise((resolve, reject) => {
    const formData = new FormData();
    batch.files.forEach((file) => {
      formData.append("files", file, relativePathOf(file));
    });

    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/upload");

    xhr.upload.addEventListener("progress", (event) => {
      if (!event.lengthComputable) {
        setProgress(
          0,
          `Пакет ${batchIndex + 1} из ${batchCount}`,
          "Передача данных...",
        );
        return;
      }

      const totalDone = uploadedBytes + event.loaded;
      const percent = totalBytes ? Math.round((totalDone / totalBytes) * 100) : 0;
      setProgress(
        percent,
        `Пакет ${batchIndex + 1} из ${batchCount}`,
        `${formatBytes(totalDone)} из ${formatBytes(totalBytes)}`,
      );
    });

    xhr.addEventListener("load", () => {
      if (xhr.status === 401) {
        reject(new Error("Сессия истекла. Войдите снова."));
        return;
      }
      if (xhr.status < 200 || xhr.status >= 300) {
        reject(new Error(xhr.responseText || "Ошибка загрузки пакета."));
        return;
      }
      resolve();
    });

    xhr.addEventListener("error", () => {
      reject(new Error("Сетевая ошибка во время загрузки."));
    });

    xhr.addEventListener("abort", () => {
      reject(new Error("Загрузка была отменена."));
    });

    xhr.send(formData);
  });
}

function buildBatches(files) {
  const batches = [];
  let currentFiles = [];
  let currentBytes = 0;

  files.forEach((file) => {
    const shouldStartNewBatch =
      currentFiles.length >= MAX_BATCH_FILES ||
      (currentFiles.length > 0 && currentBytes + file.size > MAX_BATCH_BYTES);

    if (shouldStartNewBatch) {
      batches.push({ files: currentFiles, bytes: currentBytes });
      currentFiles = [];
      currentBytes = 0;
    }

    currentFiles.push(file);
    currentBytes += file.size;
  });

  if (currentFiles.length) {
    batches.push({ files: currentFiles, bytes: currentBytes });
  }

  return batches;
}

function renderFiles(files, container, reset) {
  if (reset) {
    container.innerHTML = "";
  }

  files.forEach((file) => {
    const node = fileCardTemplate.content.firstElementChild.cloneNode(true);
    const previewShell = node.querySelector(".preview-shell");
    const link = node.querySelector(".file-name");
    const filePath = node.querySelector(".file-path");
    const extra = node.querySelector(".file-extra");

    link.href = file.url;
    link.textContent = file.name;
    filePath.textContent = file.path;

    if (file.preview && file.kind === "image") {
      const img = document.createElement("img");
      img.loading = "lazy";
      img.src = file.url;
      img.alt = file.name;
      previewShell.appendChild(img);
    } else if (file.preview && file.kind === "video") {
      const video = document.createElement("video");
      video.preload = "metadata";
      video.controls = true;
      video.src = file.url;
      previewShell.appendChild(video);
    } else {
      const placeholder = document.createElement("div");
      placeholder.className = "file-placeholder";
      placeholder.textContent = file.kind === "other" ? "FILE" : file.kind.toUpperCase();
      previewShell.appendChild(placeholder);
    }

    extra.textContent = `${formatBytes(file.size)} · ${formatDate(file.modifiedAt)}`;
    container.appendChild(node);
  });
}

function showWorkspace(visible) {
  workspaceSection.classList.toggle("hidden", !visible);
}

function setProgress(percent, label, meta) {
  progressCard.classList.remove("hidden");
  progressBarFill.style.width = `${percent}%`;
  progressPercent.textContent = `${percent}%`;
  progressLabel.textContent = label;
  progressMeta.textContent = meta;
}

function setBusyState(isBusy) {
  state.uploading = isBusy;
  uploadButton.disabled = isBusy;
  refreshHomeButton.disabled = isBusy;
  refreshGalleryButton.disabled = isBusy;
  loadMoreButton.disabled = isBusy;
  clearSelectionButton.disabled = isBusy;
  pickFilesButton.disabled = isBusy;
  pickFolderButton.disabled = isBusy;
}

function setStatus(message, kind) {
  statusMessage.textContent = message;
  statusMessage.className = "status";
  if (kind) {
    statusMessage.classList.add(kind);
  }
}

function fileKey(file) {
  return `${relativePathOf(file)}::${file.size}::${file.lastModified}`;
}

function relativePathOf(file) {
  return file.webkitRelativePath || file.relativePath || file.name;
}

function filterLabel(kind) {
  switch (kind) {
    case "image":
      return "Фото";
    case "video":
      return "Видео";
    case "other":
      return "Другое";
    default:
      return "Все";
  }
}

function formatBytes(bytes) {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }

  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let unitIndex = 0;

  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024;
    unitIndex += 1;
  }

  const precision = value >= 10 || unitIndex === 0 ? 0 : 1;
  return `${value.toFixed(precision)} ${units[unitIndex]}`;
}

function formatDate(value) {
  const date = new Date(value);
  return new Intl.DateTimeFormat("ru-RU", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
}

async function filesFromItems(items) {
  const files = [];

  for (const item of items) {
    const entry = item.webkitGetAsEntry ? item.webkitGetAsEntry() : null;
    if (!entry) {
      const file = item.getAsFile ? item.getAsFile() : null;
      if (file) {
        files.push(file);
      }
      continue;
    }

    const collected = await walkEntry(entry);
    files.push(...collected);
  }

  return files;
}

async function walkEntry(entry, prefix = "") {
  if (entry.isFile) {
    const file = await new Promise((resolve, reject) => {
      entry.file(resolve, reject);
    });

    const relativePath = prefix ? `${prefix}/${file.name}` : file.name;
    try {
      Object.defineProperty(file, "webkitRelativePath", {
        value: relativePath,
        configurable: true,
      });
    } catch (error) {
      file.relativePath = relativePath;
    }
    return [file];
  }

  if (!entry.isDirectory) {
    return [];
  }

  const reader = entry.createReader();
  const children = await readAllDirectoryEntries(reader);
  const nestedFiles = [];

  for (const child of children) {
    const nextPrefix = prefix ? `${prefix}/${entry.name}` : entry.name;
    const result = await walkEntry(child, nextPrefix);
    nestedFiles.push(...result);
  }

  return nestedFiles;
}

function readAllDirectoryEntries(reader) {
  return new Promise((resolve, reject) => {
    const entries = [];

    function readNext() {
      reader.readEntries((chunk) => {
        if (!chunk.length) {
          resolve(entries);
          return;
        }
        entries.push(...chunk);
        readNext();
      }, reject);
    }

    readNext();
  });
}

initializeApp();
