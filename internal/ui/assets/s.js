const messages = {
  'browser-cookie-missing': 'Reload the page and try again.',
  'invalid-email': 'Enter a valid email address.',
  'member-email': 'This is a member address. Sign in with it below instead.',
  'too-many-requests': 'Too many codes requested. Wait a minute and try again.',
  'mail-failed': "We couldn't send the code. Try again.",
  'code-invalid': 'That code is not right. Check the email and try again.',
  'code-expired': 'This code has expired. Request a new one.',
  'invite-code-invalid': "That code doesn't work — it may have expired or been used already. Enter your email instead."
};

const gateCodes = ['link-used', 'link-expired', 'link-revoked', 'link-not-found'];
const askEmail = "Enter your email to get access — we'll send you a code.";
const askInvite = 'Enter the invite code from your email.';
const pending = "Your request is waiting for approval. We'll email you once it's approved.";
const tooManyInvites = 'Too many attempts. Try again later.';
const fallback = 'Something went wrong. Reload the page and try again.';

const openArtifact = (url) => location.replace(url);

async function callOp(name, input) {
  try {
    const res = await fetch('/api/v1/ops/' + name, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify(input)
    });
    const body = await res.json().catch(() => null);

    if (res.ok && body) {
      return { result: body.result };
    }
    return { error: body && body.error ? body.error : {} };
  } catch {
    return { error: {} };
  }
}

function readPending(key) {
  try {
    const stored = JSON.parse(sessionStorage.getItem(key));
    return stored && stored.codeId && stored.email ? stored : null;
  } catch {
    return null;
  }
}

function writePending(key, value) {
  try {
    if (value) {
      sessionStorage.setItem(key, JSON.stringify(value));
    } else {
      sessionStorage.removeItem(key);
    }
  } catch {
    return;
  }
}

function setupLanding(landing) {
  const message = document.getElementById('message');
  const button = document.getElementById('open');
  const emailForm = document.getElementById('guest-email');
  const codeForm = document.getElementById('guest-code');
  const inviteForm = document.getElementById('guest-invite');
  const token = location.hash.slice(1);
  const target = landing.dataset.artifact ? { artifactId: landing.dataset.artifact } : { token };
  const storageKey = 'artifact-share-guest-code:' + (target.artifactId ? 'artifact:' + target.artifactId : 'token:' + token);
  let codeId = '';

  const say = (text, isError = false) => {
    message.textContent = text;
    message.classList.toggle('error', isError);
  };

  function askForEmail(text) {
    button.hidden = true;
    codeForm.hidden = true;
    inviteForm.hidden = true;
    emailForm.hidden = false;
    say(text);
    emailForm.elements.email.focus();
  }

  function askForInvite() {
    button.hidden = true;
    emailForm.hidden = true;
    codeForm.hidden = true;
    inviteForm.hidden = false;
    inviteForm.elements.code.value = '';
    say(askInvite);
    inviteForm.elements.code.focus();
  }

  function askForCode(email) {
    button.hidden = true;
    emailForm.hidden = true;
    inviteForm.hidden = true;
    codeForm.hidden = false;
    codeForm.elements.code.value = '';
    say(`We sent a code to ${email}. It is valid for 10 minutes.`);
    codeForm.elements.code.focus();
  }

  function showError(error, handlers = {}) {
    if (error.code === 'member-session') {
      location.reload();
      return;
    }
    if (handlers[error.code]) {
      handlers[error.code]();
      return;
    }
    say(messages[error.code] || fallback, true);
  }

  async function redeem() {
    button.disabled = true;

    const { result, error } = await callOp('redeem_share_link', { token });
    if (result) {
      openArtifact(result.url);
      return;
    }

    if (error.code === 'member-session' && error.details) {
      openArtifact(error.details.url);
      return;
    }
    if (gateCodes.includes(error.code)) {
      askForEmail(askEmail);
      return;
    }

    say(messages[error.code] || fallback, true);
    button.hidden = true;
  }

  emailForm.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = emailForm.querySelector('button[type="submit"]');
    const email = emailForm.elements.email.value;

    submit.disabled = true;
    const { result, error } = await callOp('request_guest_code', { ...target, email });
    submit.disabled = false;

    if (error) {
      showError(error);
      return;
    }

    codeId = result.codeId;
    writePending(storageKey, { codeId, email });
    askForCode(email);
  });

  codeForm.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = codeForm.querySelector('button[type="submit"]');

    submit.disabled = true;
    const { result, error } = await callOp('verify_guest_code', { codeId, code: codeForm.elements.code.value });
    submit.disabled = false;

    if (error) {
      showError(error, {
        'code-expired': () => {
          writePending(storageKey, null);
          askForEmail(messages['code-expired']);
        }
      });
      return;
    }

    writePending(storageKey, null);
    if (result.state === 'granted') {
      openArtifact(result.url);
      return;
    }
    codeForm.hidden = true;
    say(pending);
  });

  inviteForm.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = inviteForm.querySelector('button[type="submit"]');

    submit.disabled = true;
    const { result, error } = await callOp('redeem_guest_invite', { artifactId: target.artifactId, code: inviteForm.elements.code.value });
    submit.disabled = false;

    if (error) {
      showError(error, {
        'invite-code-invalid': () => askForEmail(messages['invite-code-invalid']),
        'too-many-requests': () => say(tooManyInvites, true)
      });
      return;
    }

    openArtifact(result.url);
  });

  document.getElementById('guest-resend').addEventListener('click', () => {
    writePending(storageKey, null);
    askForEmail(askEmail);
  });

  const haveInvite = document.getElementById('guest-have-invite');
  haveInvite.hidden = !target.artifactId;
  haveInvite.addEventListener('click', askForInvite);
  document.getElementById('guest-use-email').addEventListener('click', () => askForEmail(askEmail));

  const restored = landing.dataset.member === 'yes' ? null : readPending(storageKey);
  if (landing.dataset.artifact && location.hash === '#invite') {
    writePending(storageKey, null);
    askForInvite();
  } else if (restored && (target.artifactId || token)) {
    codeId = restored.codeId;
    askForCode(restored.email);
  } else if (landing.dataset.artifact) {
    askForEmail(askEmail);
  } else if (!token) {
    say('This link is incomplete. Ask the sender for a new one.');
  } else if (landing.dataset.member === 'yes') {
    say('You are signed in, opening the document…');
    void redeem();
  } else {
    button.hidden = false;
    button.addEventListener('click', () => void redeem());
  }
}

const landing = document.getElementById('landing');
if (landing) {
  setupLanding(landing);
}

addEventListener('message', (event) => {
  const viewer = document.querySelector('.viewer');
  const bar = document.querySelector('.artifact-bar');
  const tone = event.data && event.data.artifactShareTone;
  if (viewer && bar && event.source === viewer.contentWindow && (tone === 'dark' || tone === 'light')) {
    bar.dataset.tone = tone;
  }
});

for (const form of document.querySelectorAll('form[data-confirm]')) {
  form.addEventListener('submit', (event) => {
    if (!confirm(form.dataset.confirm)) {
      event.preventDefault();
    }
  });
}

for (const copy of document.querySelectorAll('[data-copy]')) {
  copy.addEventListener('click', async () => {
    const input = document.getElementById(copy.dataset.copy);
    input.select();
    await navigator.clipboard.writeText(input.value);
    copy.textContent = 'Copied';
  });
}
