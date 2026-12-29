import React from "react";
import "./feedback.css";

export function useStageNotices() {
  const [notices, set] = React.useState({});

  function clear(...panes) {
    if (!panes.length) { set({}); return; }
    set(previous => {
      if (!panes.some(pane => previous[pane])) return previous;
      const next = {...previous};
      for (const pane of panes) delete next[pane];
      return next;
    });
  }

  function clearSource(source) {
    set(previous => {
      if (!Object.values(previous).some(notice => notice.source === source)) return previous;
      return Object.fromEntries(Object.entries(previous).filter(([,notice]) => notice.source !== source));
    });
  }

  function show(source, notice, reveal = false) {
    if (!notice) return;
    set(previous => {
      const old = previous[notice.pane];
      if (!reveal && old?.id === notice.id && old.detail === notice.detail && old.source === source) return previous;
      return {...previous, [notice.pane]: {...notice, source, reveal}};
    });
  }

  return {notices, clear, clearSource, show};
}

export function StepNotice({notice, id, onBack, backLabel="回到输入框"}) {
  const panel = React.useRef(null);
  React.useEffect(() => {
    const node = panel.current;
    if (!notice?.reveal || !node || document.hidden) return;
    const rect = node.getBoundingClientRect();
    if (!rect.height || (rect.top >= 12 && rect.bottom <= window.innerHeight - 12)) return;
    const motion = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
    node.scrollIntoView?.({block:"nearest", behavior:motion ? "auto" : "smooth"});
  }, [notice]);

  if (!notice) return null;
  const tone = notice.tone || "error";
  return <section className="precheck-note" id={id} ref={panel}
    data-pane={notice.pane} data-tone={tone} role={tone === "error" ? "alert" : "status"} aria-atomic="true">
    <span className="precheck-symbol" aria-hidden="true">{tone === "success" ? "✓" : tone === "info" ? "i" : "!"}</span>
    <div><h3>{notice.title}</h3><p>{notice.detail}</p>
      {onBack && <button type="button" className="precheck-back" onClick={onBack}>{backLabel}</button>}
    </div>
  </section>;
}
