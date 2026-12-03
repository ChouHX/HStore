const HTML_TAG = /<\/?[a-z][^>]*>/i;

/**
 * 列表/摘要用的纯文本提取（不依赖 DOMPurify，保持首页首屏零重依赖）。
 *
 * DOMParser 在独立文档中解析 HTML，不会执行脚本、不会触发图片/外链加载，
 * 再取 textContent 即可得到安全纯文本。
 */
export function contentToPlainText(content: string): string {
  if (!content) return "";
  if (!HTML_TAG.test(content)) return content;
  if (typeof DOMParser === "undefined") {
    return content.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim();
  }
  const doc = new DOMParser().parseFromString(content, "text/html");
  // 移除可能存在的 style/script 文本内容，避免摘要里混入 CSS 或脚本代码
  doc.querySelectorAll("script,style").forEach((el) => el.remove());
  return (doc.body?.textContent ?? "").replace(/\s+/g, " ").trim();
}
