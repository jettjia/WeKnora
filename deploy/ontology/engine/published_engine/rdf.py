"""Bounded, local-text-only RDF operations, executed only inside workers."""
from collections.abc import Mapping
from decimal import Decimal
import math

from .models import MAX_RESULTS, MAX_TRIPLES, MAX_VALUE


class Rejected(ValueError):
    pass


def parse_turtle(text):
    from rdflib import Graph

    class BoundedGraph(Graph):
        def add(self, triple):
            if len(self) >= MAX_TRIPLES:
                raise Rejected("Triple budget exceeded")
            return super().add(triple)

    graph = BoundedGraph()
    # NEVER pass source/location or infer a parser from user-supplied input.
    graph.parse(data=text, format="turtle", publicID="urn:weknora:local:")
    scan_local(graph)
    return graph


def scan_local(graph):
    from rdflib import URIRef
    from rdflib.namespace import OWL, RDF

    sh = "http://www.w3.org/ns/shacl#"
    forbidden = {
        "sparql", "js", "rule", "imports", "jsFunctionName", "jsLibrary",
        "jsLibraryURL", "select", "ask", "construct", "update", "prefixes",
        "declare", "validator", "nodeValidator", "propertyValidator",
        "expression", "values", "condition",
    }
    for _, predicate, obj in graph:
        if predicate == OWL.imports:
            raise Rejected("RDF imports are disabled")
        if str(predicate).startswith(sh) and str(predicate)[len(sh):] in forbidden:
            raise Rejected("Executable or imported SHACL is disabled")
        if predicate == RDF.type and isinstance(obj, URIRef) and str(obj).startswith(sh):
            name = str(obj)[len(sh):]
            if any(token in name.lower() for token in ("sparql", "javascript", "js", "rule", "function")):
                raise Rejected("Executable SHACL types are disabled")


def parse_domain(domain):
    graphs = [parse_turtle(domain[name]) for name in ("schemaTtl", "vocabTtl", "shapesTtl")]
    count = sum(map(len, graphs))
    if count > MAX_TRIPLES:
        raise Rejected("Domain triple budget exceeded")
    return graphs, count


def check_package(domains):
    total = 0
    for domain in domains:
        _, count = parse_domain(domain)
        total += count
        if total > MAX_TRIPLES:
            raise Rejected("Package triple budget exceeded")
    return {"triples": total}


def walk_ast(node):
    from pyparsing import ParseResults
    from rdflib.plugins.sparql.parserutils import CompValue

    if isinstance(node, CompValue):
        yield node
    # ParseResults can satisfy Mapping while its named .values() is empty.
    # Visit positional children first, or top-level AST checks silently vanish.
    if isinstance(node, (list, tuple, ParseResults)):
        for value in node:
            yield from walk_ast(value)
    elif isinstance(node, Mapping):
        for value in node.values():
            yield from walk_ast(value)


def safe_query(query):
    from rdflib.plugins.sparql.algebra import translateQuery
    from rdflib.plugins.sparql.parser import parseQuery

    tree = parseQuery(query)
    if tree[1].name not in {"SelectQuery", "AskQuery"}:
        raise Rejected("Only SELECT and ASK are supported")
    for node in walk_ast(tree):
        if node.name in {"ServiceGraphPattern", "GraphGraphPattern", "DatasetClause", "Function"}:
            raise Rejected("SERVICE, GRAPH, FROM and extension functions are disabled")
        if "datasetClause" in node:
            raise Rejected("Dataset clauses are disabled")
    return translateQuery(tree)


def json_value(term):
    from rdflib import Literal

    if term is None:
        return None
    value = term.toPython() if isinstance(term, Literal) else str(term)
    if isinstance(value, bool):
        return value
    if isinstance(value, int) and abs(value) <= 2**53 - 1:
        return value
    if isinstance(value, (float, Decimal)):
        number = float(value)
        if math.isfinite(number):
            return number
    text = str(term)
    if len(text.encode("utf-8")) > MAX_VALUE:
        raise Rejected("Result value budget exceeded")
    return text


def query_domain(payload):
    from rdflib import Graph

    query = safe_query(payload["query"])
    graphs, _ = parse_domain(payload["domain"])
    own_graph = Graph()
    for graph in graphs:
        # Each independent Turtle parser already allocated its own blank-node map.
        own_graph += graph
    result = own_graph.query(query)
    if result.type == "ASK":
        return {"columns": ["ask"], "rows": [{"ask": bool(result.askAnswer)}], "total": 1, "truncated": False}
    columns = [str(v) for v in result.vars]
    rows = []
    truncated = False
    for row in result:
        if len(rows) == MAX_RESULTS:
            truncated = True
            break
        rows.append({str(k): json_value(v) for k, v in row.asdict().items()})
    return {"columns": columns, "rows": rows, "total": len(rows), "truncated": truncated}


def validate_workspace(payload):
    from pyshacl import validate
    from rdflib import Graph
    from rdflib.namespace import RDF, SH

    schema, shapes, data = [parse_turtle(payload[name]) for name in ("schemaTtl", "shapesTtl", "dataTtl")]
    if sum(map(len, (schema, shapes, data))) > MAX_TRIPLES:
        raise Rejected("Workspace triple budget exceeded")
    mode = "data" if payload["dataTtl"].strip() else "model_only"
    options = dict(inference="none", advanced=False, js=False, do_owl_imports=False,
                   inplace=False, max_validation_depth=32)
    if mode == "model_only":
        from pyshacl.entrypoints import meta_validate
        conforms, report, _ = meta_validate(shapes, **options)
        if not conforms:
            raise Rejected("Invalid SHACL shape model")
    else:
        conforms, report, _ = validate(
            data_graph=data, shacl_graph=shapes, ont_graph=schema,
            meta_shacl=True, **options,
        )
    if not isinstance(report, Graph):
        raise Rejected("SHACL validation failure")
    if mode == "model_only":
        # meta_shacl checked the shape model. Empty data is NOT an instance
        # validation claim, including shapes with explicit sh:targetNode.
        return {"uri": "workspace", "conforms": True, "source": "engine",
                "status": "model-checked", "validationMode": mode, "results": [],
                "message": "Shape model checked only; no instance data supplied or validated."}
    results = []
    for node in report.subjects(RDF.type, SH.ValidationResult):
        if len(results) >= MAX_RESULTS:
            break
        results.append({
            "severity": str(report.value(node, SH.resultSeverity) or SH.Violation).rsplit("#", 1)[-1],
            "focus_node": json_value(report.value(node, SH.focusNode)) or "",
            "path": json_value(report.value(node, SH.resultPath)) or "",
            "message": json_value(report.value(node, SH.resultMessage)) or "Constraint violation",
        })
    return {"uri": "workspace", "conforms": bool(conforms), "source": "engine",
            "status": "conforms" if conforms else "violations", "validationMode": mode,
            "message": "Instance data validated against workspace shapes.", "results": results}
