#import "Shared.h"

NS_ASSUME_NONNULL_BEGIN

typedef NSString * _Nullable (^SSCommit)(NSDictionary *value);

void SSEditTable(NSWindow *parent, NSDictionary *model, NSDictionary * _Nullable table, SSCommit commit);
void SSEditPhysicalObject(NSWindow *parent, NSString *kind, NSDictionary *model, NSDictionary * _Nullable object, SSCommit commit);
void SSEditReference(NSWindow *parent, NSDictionary *model, NSDictionary * _Nullable reference, NSString *selectedTable, SSCommit commit);
void SSEditModel(NSWindow *parent, NSDictionary *model, SSCommit commit);
void SSRunVBScriptEditor(NSWindow *parent, SSDocument *document);
void SSPreviewSQL(NSWindow *parent, NSDictionary *model);
void SSPreviewXMLDefinition(NSWindow *parent, NSString *text, NSString *extension, void (^save)(NSData *));
void SSShowIssues(NSWindow *parent, NSArray *issues, void (^locate)(NSString *identifier));

void SSShowComparison(NSWindow *parent, NSArray *changes, SSCommit commit);
void SSShowComparisonWithNotice(NSWindow *parent, NSArray *changes, NSString *notice, SSCommit commit);
void SSShowMigration(NSWindow *parent, NSDictionary *plan, NSString *path);
void SSOpenQuery(NSWindow *parent, NSString *path, NSString *sql);
void SSShowDataTool(NSWindow *parent, NSDictionary *model, NSString *selectedTable, BOOL estimate);
void SSShowStatistics(NSWindow *parent, NSDictionary *data, SSCommit commit);

void SSEditGraphObject(NSWindow *parent, NSDictionary *model, NSDictionary * _Nullable object, NSString *selected, SSCommit commit);
void SSEditInheritance(NSWindow *parent, NSDictionary *graph, NSDictionary * _Nullable inheritance, NSString *selectedEntity, SSCommit commit);

void SSChooseGeneration(NSWindow *parent, NSDictionary *model, SSCommit commit, SSCommit updateCommit);
void SSCreatePDMMapping(NSWindow *parent, NSDictionary *source, NSDictionary *target, SSCommit commit);
void SSEditPDMMapping(NSWindow *parent, NSDictionary *source, NSDictionary *target, NSDictionary *mapping, SSCommit commit);
void SSShowAnalysis(NSWindow *parent, NSArray<NSDictionary *> *models, NSString *mode, NSString *selected);
void SSManageTraces(NSWindow *parent, NSArray<NSDictionary *> *models, NSString *selected, SSCommit commit);
void SSManageTableReuse(NSWindow *parent, SSDocument *document, NSString *diagramID, NSString *selected);
void SSEditAdvancedObject(NSWindow *parent, NSDictionary *model, NSDictionary * _Nullable object, NSString *selected, SSCommit commit);
NSString *SSAdvancedClassLabel(NSString *kind);
void SSEditDBMS(NSWindow *parent, NSDictionary *dbms, SSCommit commit);
void SSOpenJDBC(NSWindow *parent, NSDictionary * _Nullable model);
void SSDesignTables(NSWindow *parent, NSDictionary *model, NSString *kind, NSString *selected, SSCommit commit);
void SSGenerateWarehouse(NSWindow *parent, NSDictionary *model, NSString *selected, SSCommit commit);
void SSCreateCubeDimensionAssociation(NSWindow *parent, NSDictionary *model, SSCommit commit);
void SSCreateFactMeasure(NSWindow *parent, NSDictionary *model, NSString *factID, SSCommit commit);
void SSCreateDimensionHierarchy(NSWindow *parent, NSDictionary *model, NSString *dimensionID, SSCommit commit);
void SSGenerateCubeData(NSWindow *parent, NSDictionary *model, NSString *diagramID);
void SSImportWorkbook(NSWindow *parent, NSDictionary *model, NSArray<NSDictionary *> *sheets, SSCommit commit);
void SSShowRepository(NSWindow *parent, SSDocument *document, NSString *path);
void SSConnectRepository(NSWindow *parent, SSDocument *document);
void SSConnectWorkItems(NSWindow *parent, SSDocument *document, NSString *requirementID, BOOL update, BOOL create);
void SSEditGlossary(NSWindow *parent, SSDocument *document);

NS_ASSUME_NONNULL_END
