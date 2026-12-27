# Synthetic encrypted PDF fixture

`encrypted-synthetic.pdf.b64` is a Base64-encoded PDF derived only from the generated `fixturePDF` test document. It contains no third-party or personal material. It was produced with pypdf 7.4.2 by copying each synthetic page into a new writer and calling `encrypt("synthetic-password")` before saving. Its standard encryption dictionary has version 2 and revision 3. The password is test data and is not used by the application.

This older encryption profile exists solely to exercise PDFium's password-required status without requiring Python or a network connection during Go tests. It is not a recommendation for protecting documents. The static encoded bytes allow the test to run with the pinned native PDFium library alone.
