(() => {
  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (reduced) return;
  const art = document.querySelector(".hero-art, .download-art");
  if (!art) return;
  window.addEventListener("pointermove", (event) => {
    const x = (event.clientX / window.innerWidth - .5) * 5;
    const y = (event.clientY / window.innerHeight - .5) * 3;
    art.style.transform = `scale(1.035) translate(${x}px, ${y}px)`;
  }, { passive: true });
})();
