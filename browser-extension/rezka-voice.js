// Мова озвучки HDRezka з прапорця.
//
// Загальні назви («Одноголосый закадровый», «Дубляж») Rezka дає і російським,
// і українським озвучкам; українську видно лише з прапорця-картинки в пункті
// списку (flags/ua.png, title «Украинский»). nodeText бере тільки текст, тож
// прапорець губився, а ReelFlow складав обидві в одну теку й питав мову, яку
// з назви не вгадати («Акіра», 13.12.2026). Українській загальній назві
// повертаємо слово «Украинский» — так Rezka сама пише частину таких озвучок,
// і ReelFlow та довідник мов reel-anime вже знають ці назви як українські.
//
// Назви команд не чіпаємо: інша назва — інша тека, і вже скачані серії
// тайтлу пішли б завантажуватися вдруге.

function rezkaFlagLang(images) {
  for (const img of images || []) {
    const src = String(img?.src || "");
    const flag = /\/flags?\/([a-z]{2})\.(?:png|svg|gif|webp)(?:[?#]|$)/i.exec(src);
    if (flag) return flag[1].toLowerCase();
    if (/украин|україн/i.test(String(img?.title || "") + " " + String(img?.alt || ""))) return "ua";
  }
  return "";
}

const REZKA_GENERIC_UA = [
  [/^одноголосый(?:\s+закадровый)?$/i, "Украинский одноголосый"],
  [/^двухголосый(?:\s+закадровый)?$/i, "Украинский двухголосый"],
  [/^многоголосый(?:\s+закадровый)?$/i, "Украинский многоголосый"],
  [/^дубляж$/i, "Украинский дубляж"]
];

function rezkaVoiceName(name, images) {
  const clean = String(name || "").replace(/\s+/g, " ").trim();
  if (!clean || rezkaFlagLang(images) !== "ua" || /укра[иі]н|україн/i.test(clean)) return clean;
  for (const [pattern, ukrainian] of REZKA_GENERIC_UA) if (pattern.test(clean)) return ukrainian;
  return clean;
}

// Назва озвучки з вузла сторінки: текст + прапорці всередині нього.
function rezkaVoiceOf(node, text) {
  if (!node) return text || "";
  const images = [...(node.querySelectorAll?.("img") || [])].map(img => ({src: img.getAttribute("src") || img.src || "", title: img.getAttribute("title") || "", alt: img.getAttribute("alt") || ""}));
  return rezkaVoiceName(text, images);
}

if (typeof module !== "undefined") module.exports = {rezkaFlagLang, rezkaVoiceName, rezkaVoiceOf};
