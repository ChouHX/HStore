/** 关闭后「今天不再提示」的标记：记录到具体日期，跨天自动失效。 */
export function popupTodayKey(id: number): string {
  const d = new Date();
  const day = `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, "0")}${String(d.getDate()).padStart(2, "0")}`;
  return `faka_popup_mute_${id}_${day}`;
}

/** 当天是否已被「今天不再提示」静音，供首页决定是否自动弹出。 */
export function isPopupMutedToday(id: number): boolean {
  try {
    return Boolean(localStorage.getItem(popupTodayKey(id)));
  } catch {
    return false;
  }
}
