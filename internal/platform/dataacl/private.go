package dataacl

// PrivateDirSDDL is a folder the orders command's ensureFolders creates (digi-mcp G-160): owned by Administrators, cut
// from its parent, Full Control for SYSTEM and Administrators — handed down to everything created inside — and nothing
// for anyone else. The connector writes orders there as LocalSystem; an ERP importer that must read it runs as LocalSystem
// or an administrator, or a person gives its account an entry (or the folder is locked down with a trusted writer).
const PrivateDirSDDL = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
