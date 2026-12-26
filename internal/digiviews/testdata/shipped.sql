-- The Digi views, version 0.2.0. Written by: go test ./internal/digiviews -run TheShippedText -update

CREATE VIEW digi.account_card AS
SELECT CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN a.City END AS City
FROM dbo.Accounts AS a
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_card' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_card' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END;
GO

CREATE VIEW digi.account_balance AS
SELECT CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.Balance END AS Balance
FROM dbo.Accounts AS a
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_balance' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_balance' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END;
GO

CREATE VIEW digi.account_docs AS
SELECT CASE WHEN k.ok = 1 THEN s.ID END AS ID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.DocNumber END AS DocNumber,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN s.DueDate END AS DueDate,
  CASE WHEN k.ok = 1 THEN s.Reference END AS Reference,
  CASE WHEN k.ok = 1 THEN s.Currency END AS Currency,
  CASE WHEN k.ok = 1 THEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END END AS is_opposite,
  CASE WHEN k.ok = 1 THEN s.TFtal END AS TFtal,
  CASE WHEN k.ok = 1 THEN (ISNULL(s.TFtalVat, 0) + ISNULL(s.TFtalVatFree, 0)) * (1 - ISNULL(s.DiscountPrc, 0) / 100.0) END AS before_vat
FROM dbo.Stock AS s
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_docs' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_docs' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.account_doc_lines AS
SELECT CASE WHEN k.ok = 1 THEN m.ID END AS ID,
  CASE WHEN k.ok = 1 THEN m.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN m.LineNum END AS LineNum,
  CASE WHEN k.ok = 1 THEN m.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN m.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN m.Quantity END AS Quantity,
  CASE WHEN k.ok = 1 THEN m.Price END AS Price,
  CASE WHEN k.ok = 1 THEN m.DiscountPrc END AS DiscountPrc,
  CASE WHEN k.ok = 1 THEN m.TFtal END AS TFtal,
  CASE WHEN k.ok = 1 THEN CASE WHEN m.Status = 1 THEN m.SupplyQuantity ELSE 0 END END AS to_supply,
  CASE WHEN k.ok = 1 THEN m.BaseMoveID END AS BaseMoveID
FROM dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_doc_lines' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_doc_lines' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.account_purchases AS
SELECT CASE WHEN k.ok = 1 THEN m.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.DocNumber END AS DocNumber,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN m.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN i.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN i.SortGroup END AS SortGroup,
  CASE WHEN k.ok = 1 THEN CASE WHEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END = 1 THEN -m.Quantity ELSE m.Quantity END END AS quantity,
  CASE WHEN k.ok = 1 THEN CASE WHEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END = 1 THEN -1 ELSE 1 END * m.TFtal * (1 - ISNULL(s.DiscountPrc, 0) / 100.0) END AS before_vat
FROM dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID INNER JOIN dbo.Items AS i ON i.ItemKey = m.ItemKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_purchases' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.sales_types')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_purchases' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.sales_types')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0;
GO

CREATE VIEW digi.account_cheques AS
SELECT CASE WHEN k.ok = 1 THEN c.ID END AS ID,
  CASE WHEN k.ok = 1 THEN c.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN c.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN c.SuF END AS SuF,
  CASE WHEN k.ok = 1 THEN c.BadCheqFlag END AS BadCheqFlag
FROM dbo.Cheqs AS c INNER JOIN dbo.Stock AS s ON s.ID = c.StockID
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_cheques' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND c.AccKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_cheques' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND c.AccKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.account_ledger AS
SELECT CASE WHEN k.ok = 1 THEN m.ID END AS ID,
  CASE WHEN k.ok = 1 THEN j.TransID END AS TransID,
  CASE WHEN k.ok = 1 THEN j.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN j.DueDate END AS DueDate,
  CASE WHEN k.ok = 1 THEN j.Referance END AS Referance,
  CASE WHEN k.ok = 1 THEN j.TransType END AS TransType,
  CASE WHEN k.ok = 1 THEN m.DebitCredit END AS DebitCredit,
  CASE WHEN k.ok = 1 THEN m.SuF END AS SuF,
  CASE WHEN k.ok = 1 THEN m.FullMatch END AS FullMatch
FROM dbo.JurnalTransMoves AS m INNER JOIN dbo.JurnalTrans AS j ON j.TransID = m.TransID
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_ledger' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND m.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END AND j.Status = 1
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_ledger' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND m.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END AND j.Status = 1;
GO

CREATE VIEW digi.account_open_items AS
SELECT CASE WHEN k.ok = 1 THEN o.JTID END AS JTID,
  CASE WHEN k.ok = 1 THEN o.JTVALUEDATE END AS JTVALUEDATE,
  CASE WHEN k.ok = 1 THEN o.JTDUEDATE END AS JTDUEDATE,
  CASE WHEN k.ok = 1 THEN o.JTREF END AS JTREF,
  CASE WHEN k.ok = 1 THEN o.JTTRANSTYPE END AS JTTRANSTYPE,
  CASE WHEN k.ok = 1 THEN o.JTMDEBITCREDIT END AS JTMDEBITCREDIT,
  CASE WHEN k.ok = 1 THEN o.JTMSUF END AS JTMSUF,
  CASE WHEN k.ok = 1 THEN o.OPENSUF END AS OPENSUF
FROM dbo.VOPENJURNALMATCH AS o
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'account_open_items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND o.AACCOUNTKEY = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END AND o.OPENSUF <> 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'account_open_items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND o.AACCOUNTKEY = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END AND o.OPENSUF <> 0;
GO

CREATE VIEW digi.items AS
SELECT CASE WHEN k.ok = 1 THEN i.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN i.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN i.SortGroup END AS SortGroup,
  CASE WHEN k.ok = 1 THEN i.SalesUnit END AS SalesUnit
FROM dbo.Items AS i
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0;
GO

CREATE VIEW digi.doc_types AS
SELECT CASE WHEN k.ok = 1 THEN d.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN d.DocName END AS DocName,
  CASE WHEN k.ok = 1 THEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), d.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END END AS is_opposite
FROM dbo.DocumentsDef AS d
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'doc_types' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND CHARINDEX(',' + CONVERT(varchar(11), d.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'doc_types' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND CHARINDEX(',' + CONVERT(varchar(11), d.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0;
GO

CREATE VIEW digi.docs AS
SELECT CASE WHEN k.ok = 1 THEN s.ID END AS ID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.DocNumber END AS DocNumber,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN s.DueDate END AS DueDate,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN s.Agent END AS Agent
FROM dbo.Stock AS s INNER JOIN dbo.Accounts AS a ON a.AccountKey = s.AccountKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'docs' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'docs' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.docs_amounts AS
SELECT CASE WHEN k.ok = 1 THEN s.ID END AS ID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.DocNumber END AS DocNumber,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN s.DueDate END AS DueDate,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN s.Agent END AS Agent,
  CASE WHEN k.ok = 1 THEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END END AS is_opposite,
  CASE WHEN k.ok = 1 THEN s.Currency END AS Currency,
  CASE WHEN k.ok = 1 THEN s.DiscountPrc END AS DiscountPrc,
  CASE WHEN k.ok = 1 THEN s.VatPrc END AS VatPrc,
  CASE WHEN k.ok = 1 THEN s.TFtal END AS TFtal,
  CASE WHEN k.ok = 1 THEN (ISNULL(s.TFtalVat, 0) + ISNULL(s.TFtalVatFree, 0)) * (1 - ISNULL(s.DiscountPrc, 0) / 100.0) END AS before_vat
FROM dbo.Stock AS s INNER JOIN dbo.Accounts AS a ON a.AccountKey = s.AccountKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'docs_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'docs_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.doc_lines AS
SELECT CASE WHEN k.ok = 1 THEN m.ID END AS ID,
  CASE WHEN k.ok = 1 THEN m.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN m.LineNum END AS LineNum,
  CASE WHEN k.ok = 1 THEN m.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN m.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN m.Quantity END AS Quantity,
  CASE WHEN k.ok = 1 THEN CASE WHEN m.Status = 1 THEN m.SupplyQuantity ELSE 0 END END AS to_supply,
  CASE WHEN k.ok = 1 THEN m.BaseMoveID END AS BaseMoveID
FROM dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID INNER JOIN dbo.Accounts AS a ON a.AccountKey = s.AccountKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'doc_lines' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'doc_lines' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.doc_lines_amounts AS
SELECT CASE WHEN k.ok = 1 THEN m.ID END AS ID,
  CASE WHEN k.ok = 1 THEN m.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN s.DocumentID END AS DocumentID,
  CASE WHEN k.ok = 1 THEN s.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN m.LineNum END AS LineNum,
  CASE WHEN k.ok = 1 THEN m.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN m.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN m.Quantity END AS Quantity,
  CASE WHEN k.ok = 1 THEN CASE WHEN m.Status = 1 THEN m.SupplyQuantity ELSE 0 END END AS to_supply,
  CASE WHEN k.ok = 1 THEN m.BaseMoveID END AS BaseMoveID,
  CASE WHEN k.ok = 1 THEN m.Price END AS Price,
  CASE WHEN k.ok = 1 THEN m.DiscountPrc END AS DiscountPrc,
  CASE WHEN k.ok = 1 THEN m.TFtal END AS TFtal,
  CASE WHEN k.ok = 1 THEN CASE WHEN CASE WHEN CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 THEN 1 ELSE 0 END = 1 THEN -1 ELSE 1 END * m.TFtal * (1 - ISNULL(s.DiscountPrc, 0) / 100.0) END AS before_vat
FROM dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID INNER JOIN dbo.Accounts AS a ON a.AccountKey = s.AccountKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'doc_lines_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'doc_lines_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.cheques AS
SELECT CASE WHEN k.ok = 1 THEN c.ID END AS ID,
  CASE WHEN k.ok = 1 THEN c.StockID END AS StockID,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN c.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN c.SuF END AS SuF,
  CASE WHEN k.ok = 1 THEN c.BadCheqFlag END AS BadCheqFlag
FROM dbo.Cheqs AS c INNER JOIN dbo.Stock AS s ON s.ID = c.StockID INNER JOIN dbo.Accounts AS a ON a.AccountKey = c.AccKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'cheques' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = c.AccKey
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'cheques' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND s.AccountKey = c.AccKey
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.doc_types')) + ',') > 0
  AND SESSION_CONTEXT(N'digi.opposite_types') IS NOT NULL
  AND NOT (CHARINDEX(',' + CONVERT(varchar(11), s.DocumentID) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.opposite_types')) + ',') > 0 AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0));
GO

CREATE VIEW digi.customers AS
SELECT CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN a.SortGroup END AS SortGroup,
  CASE WHEN k.ok = 1 THEN a.City END AS City,
  CASE WHEN k.ok = 1 THEN a.Agent END AS Agent,
  CASE WHEN k.ok = 1 THEN a.CreditTermsCode END AS CreditTermsCode
FROM dbo.Accounts AS a
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'customers' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'customers' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END);
GO

CREATE VIEW digi.customers_amounts AS
SELECT CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN a.Balance END AS Balance
FROM dbo.Accounts AS a
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'customers_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'customers_amounts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END);
GO

CREATE VIEW digi.customers_credit AS
SELECT CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN a.FullName END AS FullName,
  CASE WHEN k.ok = 1 THEN a.Balance END AS Balance,
  CASE WHEN k.ok = 1 THEN a.MaxObligo END AS MaxObligo,
  CASE WHEN k.ok = 1 THEN a.obligoDelivery END AS obligoDelivery,
  CASE WHEN k.ok = 1 THEN a.obligolaybuy END AS obligolaybuy
FROM dbo.Accounts AS a
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'customers_credit' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END)
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'customers_credit' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END);
GO

CREATE VIEW digi.ledger AS
SELECT CASE WHEN k.ok = 1 THEN m.ID END AS ID,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN j.TransID END AS TransID,
  CASE WHEN k.ok = 1 THEN j.ValueDate END AS ValueDate,
  CASE WHEN k.ok = 1 THEN j.DueDate END AS DueDate,
  CASE WHEN k.ok = 1 THEN j.Referance END AS Referance,
  CASE WHEN k.ok = 1 THEN j.TransType END AS TransType,
  CASE WHEN k.ok = 1 THEN m.DebitCredit END AS DebitCredit,
  CASE WHEN k.ok = 1 THEN m.SuF END AS SuF,
  CASE WHEN k.ok = 1 THEN m.FullMatch END AS FullMatch
FROM dbo.JurnalTransMoves AS m INNER JOIN dbo.JurnalTrans AS j ON j.TransID = m.TransID INNER JOIN dbo.Accounts AS a ON a.AccountKey = m.AccountKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'ledger' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END) AND j.Status = 1
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'ledger' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END) AND j.Status = 1;
GO

CREATE VIEW digi.open_items AS
SELECT CASE WHEN k.ok = 1 THEN o.JTMID END AS JTMID,
  CASE WHEN k.ok = 1 THEN a.AccountKey END AS AccountKey,
  CASE WHEN k.ok = 1 THEN o.JTID END AS JTID,
  CASE WHEN k.ok = 1 THEN o.JTVALUEDATE END AS JTVALUEDATE,
  CASE WHEN k.ok = 1 THEN o.JTDUEDATE END AS JTDUEDATE,
  CASE WHEN k.ok = 1 THEN o.JTREF END AS JTREF,
  CASE WHEN k.ok = 1 THEN o.JTTRANSTYPE END AS JTTRANSTYPE,
  CASE WHEN k.ok = 1 THEN o.JTMDEBITCREDIT END AS JTMDEBITCREDIT,
  CASE WHEN k.ok = 1 THEN o.JTMSUF END AS JTMSUF,
  CASE WHEN k.ok = 1 THEN o.OPENSUF END AS OPENSUF
FROM dbo.VOPENJURNALMATCH AS o INNER JOIN dbo.Accounts AS a ON a.AccountKey = o.AACCOUNTKEY
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'open_items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END) AND o.OPENSUF <> 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'open_items' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(a.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), a.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.population')) + ',') > 0
  AND (CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) = N'*' OR a.AccountKey = CASE WHEN LEN(CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) > 0 AND CONVERT(nvarchar(4000), CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')))) COLLATE Latin1_General_BIN2 = CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account')) COLLATE Latin1_General_BIN2 THEN CONVERT(varchar(15), CONVERT(nvarchar(4000), SESSION_CONTEXT(N'digi.account'))) END) AND o.OPENSUF <> 0;
GO

CREATE VIEW digi.prices AS
SELECT CASE WHEN k.ok = 1 THEN p.ID END AS ID,
  CASE WHEN k.ok = 1 THEN p.PriceListNumber END AS PriceListNumber,
  CASE WHEN k.ok = 1 THEN n.PriceListName END AS PriceListName,
  CASE WHEN k.ok = 1 THEN p.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN p.Price END AS Price,
  CASE WHEN k.ok = 1 THEN p.CurrencyCode END AS CurrencyCode,
  CASE WHEN k.ok = 1 THEN p.DatF END AS DatF
FROM dbo.PriceLists AS p INNER JOIN dbo.PriceListNames AS n ON n.PriceListID = p.PriceListNumber
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'prices' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND CHARINDEX(',' + CONVERT(varchar(11), p.PriceListNumber) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.price_lists')) + ',') > 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'prices' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND CHARINDEX(',' + CONVERT(varchar(11), p.PriceListNumber) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.price_lists')) + ',') > 0;
GO

CREATE VIEW digi.stock AS
SELECT CASE WHEN k.ok = 1 THEN i.ItemKey END AS ItemKey,
  CASE WHEN k.ok = 1 THEN i.ItemName END AS ItemName,
  CASE WHEN k.ok = 1 THEN w.Warehouse END AS Warehouse,
  CASE WHEN k.ok = 1 THEN w.ItemWarhBal END AS on_hand
FROM dbo.vBalItemWarehouse AS w INNER JOIN dbo.Items AS i ON i.ItemKey = w.ItemKey
CROSS APPLY (SELECT CASE WHEN CHARINDEX(',' + 'stock' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0
  THEN 1 ELSE 0 END AS ok) AS k
WHERE CHARINDEX(',' + 'stock' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0
  AND ISNULL(i.Dumi, 0) = 0 AND CHARINDEX(',' + CONVERT(varchar(11), i.SortGroup) + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.item_groups')) + ',') > 0;
GO

CREATE VIEW digi.doc_type_counts AS
SELECT d.DocumentID,
  CONVERT(varchar(64), HASHBYTES('SHA2_256', CONCAT(d.DocName, N'|', d.UpdatFJurnal, N'|', d.SalesDoc, N'|', d.ForseenOrder, N'|', d.StockUpdate, N'|', d.StockInOut)), 2) AS definition_hash,
  (SELECT COUNT(*) FROM dbo.Stock AS s WHERE s.DocumentID = d.DocumentID AND s.ValueDate >= DATEADD(year, -1, GETDATE())) AS year_count
FROM dbo.DocumentsDef AS d
WHERE CHARINDEX(',' + 'doc_type_counts' + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'digi.views')) + ',') > 0;
GO
