  // Android's back gesture leaves an app that has nothing to go back to, and the app alone knows
  // what "back" means here. So keep some steps in the browser's history; each swipe takes one,
  // and what's on screen decides where it goes.
  // Chrome skips steps added without a tap since the last swipe, so they are only added on a tap.
  const BACK_STEPS = 20;

  function shown(el) {
    return !!el && !el.hidden && el.offsetParent !== null;
  }

  function closeTopDialog(open) {
    const dialog = open.find(d => d.contains(document.activeElement)) || open.at(-1);
    // As with Escape, a dialog may refuse, or close in its own way.
    if (dialog.dispatchEvent(new Event('cancel', {cancelable: true})) && dialog.open) dialog.close();
    return !dialog.open;
  }

  // Undo the last thing opened, or go to the session before. False when there's nothing left.
  function goBack() {
    const dialogs = [...document.querySelectorAll('dialog[open]')].filter(d => d.matches(':modal'));
    if (dialogs.length) return closeTopDialog(dialogs);
    const files = elFileSheet.classList;
    if (!modelMenu.hidden) closeModelMenu();
    else if (drawerPages.length) backFromTool();
    else if (files.contains('open') && files.contains('fullscreen')) setReaderFull(false);
    else if (files.contains('open') && files.contains('tree-open') && !wideReader.matches) toggleFileTree(false);
    else if (files.contains('open') && shown($('btnFileBack'))) $('btnFileBack').click();
    else if (skillsPageBack()) skillsPageBack().click();
    else if (document.querySelector('.sheet.open:not(#fileSheet)') || (files.contains('open') && !workPaneView())) closeOverlays();
    else if (elDrawer.classList.contains('open') && !sideDocked()) backInDrawer();
    else if (workPaneView()) closeWorkPane();
    else if (!filePicker.hidden) filePicker.hidden = true;
    else if (shown(elSlashMenu)) closeSlashMenu();
    else if (!$('turnJumpPop').hidden) toggleTurnJumpPop(false);
    else if (!$('chatFindBar').hidden) closeChatFind();
    else if (superviseForm) closeSuperviseForm();
    else if (findVisit(-1) >= 0) goVisit(-1);
    else return false;
    return true;
  }

  // The back button inside Skills. Not while something is typed there: closing the page keeps that,
  // and the button would throw it away.
  function skillsPageBack() {
    if (workPaneView() !== 'skills') return null;
    if ([...$('workToolsAdmin').querySelectorAll('input, textarea')].some(f => f.value !== f.defaultValue)) return null;
    return [$('btnWorkCatalogBack'), $('btnWorkAdminBack')].find(shown);
  }

  function backInDrawer() {
    if (shown($('workNewProjForm'))) toggleWorkNewProjectForm(false);
    else if ($('sessFilter').value) {
      $('sessFilter').value = '';
      elDrawer.classList.remove('searching');
      renderSessions();
    } else if (elDrawer.classList.contains('choosing-host') && machineFilter) selectDrawerHost(machineFilter);
    else closeOverlays();
  }

  if (isAndroid) {
    if (history.state?.dxhBack === undefined) history.replaceState({dxhBack: backAt}, '');
    window.addEventListener('click', ev => {
      if (!ev.isTrusted || navigator.userActivation?.isActive === false) return;
      while (backAt < BACK_STEPS) history.pushState({dxhBack: ++backAt}, '');
    }, true);
    window.addEventListener('popstate', ev => {
      const at = ev.state?.dxhBack;
      if (at === undefined) { // a link to a place on this page, not a swipe
        history.replaceState({dxhBack: ++backAt}, '');
        pageAddress = location.href;
        return;
      }
      // Steps remember the address they were added at; the computer may have changed since.
      if (location.href !== pageAddress) setAddress(pageAddress);
      const swiped = at < backAt;
      backAt = at;
      if (!swiped || goBack()) return;
      showToast('Go back once more to leave dxh');
      if (at) { backAt = 0; history.go(-at); } // drop the steps left over, so the next swipe leaves
    });
  }
