let active = false;

browser.browserAction.onClicked.addListener((tab) => {
  active = !active;
  browser.tabs.sendMessage(tab.id, { type: "TOGGLE", active });
});