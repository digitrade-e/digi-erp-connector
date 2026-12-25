-- A small Hashavshevet database for tests: the vendor's own table and column names and types, and only the columns a
-- test here reads or the seed needs. This repository is public: no column a client uses in a way of its own, and no
-- name, note or number of any client. Add a column when a test needs it.
CREATE TABLE dbo.Accounts (
  ID int NOT NULL PRIMARY KEY,
  AccountKey varchar(15) NOT NULL UNIQUE,
  FullName varchar(50) NULL,
  SortGroup int NULL,
  City varchar(20) NULL,
  Agent int NULL,
  Balance float NULL,
  MaxCredit float NULL
);
CREATE TABLE dbo.Items (
  ID int NOT NULL PRIMARY KEY,
  ItemKey varchar(20) NOT NULL UNIQUE,
  ItemName varchar(100) NULL,
  SortGroup int NULL,
  Price float NULL,
  Currency varchar(5) NULL,
  SalesUnit varchar(5) NULL,
  BarCode varchar(20) NULL
);
CREATE TABLE dbo.PriceListNames (
  PriceListID int NOT NULL PRIMARY KEY,
  PriceListName varchar(50) NULL
);
CREATE TABLE dbo.PriceLists (
  ID int NOT NULL PRIMARY KEY,
  ItemKey varchar(20) NULL,
  Price float NULL,
  CurrencyCode varchar(5) NULL,
  PriceListNumber int NULL,
  DatF datetime NULL
);
CREATE TABLE dbo.ExtraNotes (
  ID int NOT NULL PRIMARY KEY,
  KeF varchar(20) NULL,
  Note varchar(250) NULL,
  ItemFlag tinyint NULL,
  NoteID int NULL
);
CREATE TABLE dbo.DocumentsDef (
  DocumentID int NOT NULL PRIMARY KEY,
  DocName varchar(50) NULL,
  UpdatFJurnal smallint NULL,
  SalesDoc tinyint NULL,
  ForseenOrder smallint NULL,
  StockUpdate smallint NULL,
  StockInOut tinyint NULL
);
CREATE TABLE dbo.Stock (
  ID int NOT NULL PRIMARY KEY,
  DocumentID int NULL,
  DocNumber int NULL,
  Status smallint NULL,
  AccountKey varchar(15) NULL,
  AccountName varchar(50) NULL,
  ValueDate datetime NULL,
  DueDate datetime NULL,
  TFtal float NULL,
  TFtalVat float NULL,
  VatPrc float NULL,
  Reference int NULL,
  Remarks varchar(250) NULL,
  Warehouse int NULL,
  Agent int NULL,
  Currency varchar(5) NULL,
  DocCancel tinyint NULL
);
CREATE TABLE dbo.StockMoves (
  ID int NOT NULL PRIMARY KEY,
  StockID int NULL,
  DocumentID int NULL,
  ItemKey varchar(20) NULL,
  ItemName varchar(100) NULL,
  Warehouse int NULL,
  Status smallint NULL,
  Price float NULL,
  Quantity float NULL,
  SupplyQuantity float NULL,
  DiscountPrc float NULL,
  TFtal float NULL,
  BaseMoveID int NULL
);
CREATE TABLE dbo.JurnalTrans (
  TransID int NOT NULL PRIMARY KEY,
  TransType varchar(5) NULL,
  Referance int NULL,
  Description varchar(250) NULL,
  ValueDate datetime NULL,
  DueDate datetime NULL,
  Status tinyint NULL,
  StockID int NULL,
  suF float NULL
);
CREATE TABLE dbo.JurnalTransMoves (
  ID int NOT NULL PRIMARY KEY,
  TransID int NULL,
  AccountKey varchar(15) NULL,
  DebitCredit tinyint NULL,
  SuF float NULL,
  FullMatch tinyint NULL
);
GO
CREATE VIEW dbo.vBalItemWarehouse AS
SELECT m.ItemKey, m.Warehouse, SUM(m.SupplyQuantity * d.StockUpdate) AS ItemWarhBal
FROM dbo.StockMoves m INNER JOIN dbo.DocumentsDef d ON m.DocumentID = d.DocumentID
WHERE d.StockUpdate <> 0 AND m.Status = 1
GROUP BY m.ItemKey, m.Warehouse;
