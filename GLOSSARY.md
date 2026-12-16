# arduino-app-cli

Runs App Lab apps on UNO Q / VENTUNO Q boards, with the bricks and AI models they use.

## Models

**Curated model**:
A model declared in the release's models catalog, so its id alone is enough to install it.
_Avoid_: declared model, known model, dry model, built-in model, internal model

**User model**:
A model the catalog does not declare, obtained from a source the user supplied. It comes in two kinds: HF and EI.
_Avoid_: ad-hoc model, custom model

**User model (HF)**:
A user model downloaded from a Hugging Face file URL.
_Avoid_: llamacpp model, user download

**User model (EI)**:
A user model deployed from the user's own Edge Impulse project.
_Avoid_: custom model, EI custom model

**Installed**:
A model whose files are fully present on the board.

**Not installed**:
A model whose files are absent from the board.
_Avoid_: missing, absent

**Downloading**:
A model whose transfer is in progress or was interrupted before it finished.
_Avoid_: partial, incomplete
