export type ToastType = "error" | "success" | "info";

export const TOAST_EVENT = "toast:show";

function show(message: string, type: ToastType) {
  const text = type === "success" ? message : message.charAt(0).toUpperCase() + message.slice(1);
  document.dispatchEvent(new CustomEvent(TOAST_EVENT, { detail: { message: text, type } }));
}

export const toast = {
  error: (message: string) => show(message, "error"),
  success: (message: string) => show(message, "success"),
  info: (message: string) => show(message, "info"),
};
