// Мова озвучки HDRezka з прапорця. Запуск: node --test browser-extension/*.test.js
const test = require("node:test");
const assert = require("node:assert");
const {rezkaFlagLang, rezkaVoiceName} = require("./rezka-voice.js");

const ua = [{src: "https://static.hdrezka.ac/i/flags/ua.png", title: "Украинский", alt: ""}];

test("Ukrainian flag turns a generic Rezka label into its Ukrainian name", () => {
  assert.equal(rezkaVoiceName("Одноголосый закадровый", ua), "Украинский одноголосый");
  assert.equal(rezkaVoiceName("Многоголосый закадровый", ua), "Украинский многоголосый");
  assert.equal(rezkaVoiceName("Дубляж", ua), "Украинский дубляж");
  assert.equal(rezkaVoiceName("Одноголосый закадровый", [{src: "", title: "Украинский"}]), "Украинский одноголосый");
});

test("labels without a Ukrainian flag, team names and already-Ukrainian names stay as they are", () => {
  assert.equal(rezkaVoiceName("Одноголосый закадровый", []), "Одноголосый закадровый");
  assert.equal(rezkaVoiceName("Одноголосый закадровый", [{src: "/i/flags/ru.png"}]), "Одноголосый закадровый");
  assert.equal(rezkaVoiceName("Amanogawa", ua), "Amanogawa");
  assert.equal(rezkaVoiceName("Украинский многоголосый", ua), "Украинский многоголосый");
  assert.equal(rezkaVoiceName("Дубляж (новый)", ua), "Дубляж (новый)");
});

test("flag language is read from the image path or its title", () => {
  assert.equal(rezkaFlagLang([{src: "https://static.hdrezka.ac/i/flags/ua.png?1"}]), "ua");
  assert.equal(rezkaFlagLang([{src: "/i/flags/kz.svg"}]), "kz");
  assert.equal(rezkaFlagLang([{src: "/i/hd.png", title: "Українська"}]), "ua");
  assert.equal(rezkaFlagLang([{src: "/i/premium.png"}]), "");
});
