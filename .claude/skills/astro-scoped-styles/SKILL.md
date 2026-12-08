---
name: astro-scoped-styles
description: Keep Astro component styles scoped, including on elements created in the browser, by copying the data-astro-cid-* attribute instead of using :global() or is:global. Use whenever writing or editing styles or client scripts in a .astro file, especially with createElement, innerHTML, table rows, toasts, modals or other runtime DOM, when runtime elements show up unstyled, or when about to write :global.
---

# Scoped styles for runtime elements in Astro

Don't use `:global()` or `<style is:global>` in this project. Global selectors can collide with the same class name elsewhere. If runtime elements are unstyled, give them the component's scope attribute instead.

## Why they are unstyled

At build time Astro rewrites `.toast` to `.toast[data-astro-cid-<hash>]` and adds that attribute to the elements written in the component's template. Elements created in the browser never get it, so the selector doesn't match.

## The pattern

Read the attribute name from an element that Astro did tag, then copy it onto what you create.

```astro
<div id="toast-container"></div>

<script>
    const container = document.getElementById("toast-container")!;
    const scopeAttr = container.getAttributeNames().find((name) => name.startsWith("data-astro-cid-"));
    if (!scopeAttr) throw new Error("No Astro scope attribute on #toast-container");

    const applyScope = (el: Element) => {
        el.setAttribute(scopeAttr, "");
        el.querySelectorAll("*").forEach((child) => child.setAttribute(scopeAttr, ""));
    };

    const el = document.createElement("div");
    el.className = "toast";
    el.innerHTML = `<span class="toast__message"></span>`;
    applyScope(el);
    container.appendChild(el);
</script>

<style lang="scss">
    .toast {
        &__message { flex: 1; }
    }
</style>
```

`web/src/components/Toast.astro` is a working example.

## Things that break it

- **No `<style>` block in the component.** Astro then has no reason to add the attribute.
- **Wrong anchor.** Use a plain HTML element written in the same `.astro` file as the styles. An element rendered by a child component carries a different hash, or more than one.
- **Content added after `applyScope`.** Any later `innerHTML` or `createElement` inside the element needs the attribute too.
- **`innerHTML` on an existing element**, such as `tableBody.innerHTML = "<tr>..."`. The container is already tagged but the new children aren't, so run `tableBody.querySelectorAll("*")` and tag each one.
- **Changing `scopedStyleStrategy`** in `astro.config.mjs`. This relies on the default, `"attribute"`.

Don't add `astro-scope` to get the hash. It imports private Astro files and fails to load on Astro 7.4.14.

## Replacing existing `:global`

1. Tag the runtime elements as above, at every place they are created.
2. Remove `:global()` or `is:global`.
3. Check the cascade: a scoped selector has higher specificity than the global one, so it may now override rules in `web/src/styles/`.

Styles that are meant to be shared across the app belong in `web/src/styles/`. Don't move a component's own styles there just to avoid scoping.

If something can't be tagged, such as markup a third-party library keeps re-rendering, explain that and ask before using `:global`.

## Verify

Run `pnpm run build` in `web/`, then trigger the runtime elements in the browser and confirm they carry the same `data-astro-cid-*` attribute as the CSS selectors. A passing build alone doesn't show that the elements were tagged.
