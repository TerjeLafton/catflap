package controller

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/terjelafton/catflap/internal/config"
)

type HTTPRouteReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func (r *HTTPRouteReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gatewayv1.HTTPRoute{}).
		Complete(r)
}

func (r *HTTPRouteReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx).WithValues("controller", "HTTPRoute")

	var route gatewayv1.HTTPRoute
	if err := r.Get(ctx, req.NamespacedName, &route); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var myGateways []gatewayv1.Gateway
	for _, parentRef := range route.Spec.ParentRefs {
		ns := route.Namespace
		if parentRef.Namespace != nil {
			ns = string(*parentRef.Namespace)
		}

		var gateway gatewayv1.Gateway
		if err := r.Get(ctx, client.ObjectKey{Name: string(parentRef.Name), Namespace: ns}, &gateway); err != nil {
			if apierrors.IsNotFound(err) {
				log.Info("parentRef gateway not found, skipping", "name", parentRef.Name)
				continue
			}
			return ctrl.Result{}, err
		}

		var gatewayClass gatewayv1.GatewayClass
		if err := r.Get(ctx, client.ObjectKey{Name: string(gateway.Spec.GatewayClassName)}, &gatewayClass); err != nil {
			if apierrors.IsNotFound(err) {
				log.Info("gatewayclass not found, skipping", "name", gateway.Spec.GatewayClassName)
				continue
			}
			return ctrl.Result{}, err
		}

		if gatewayClass.Spec.ControllerName != controllerName {
			continue
		}

		myGateways = append(myGateways, gateway)
	}

	if len(myGateways) == 0 {
		return ctrl.Result{}, nil
	}

	var routes gatewayv1.HTTPRouteList
	if err := r.List(ctx, &routes); err != nil {
		log.Error(err, "failed to fetch HTTPRoutes")
		return ctrl.Result{}, err
	}

	for _, gateway := range myGateways {
		cfg := buildConfig(gateway.GetName(), gateway.GetNamespace(), routes)

		data, err := json.Marshal(cfg)
		if err != nil {
			log.Error(err, "failed to marshal config")
			return ctrl.Result{}, err
		}

		var configMap corev1.ConfigMap
		configMapKey := client.ObjectKey{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.GetName()),
			Namespace: gateway.GetNamespace(),
		}
		if err := r.Get(ctx, configMapKey, &configMap); err != nil {
			log.Error(err, "failed to fetch ConfigMap")
			return ctrl.Result{}, err
		}

		configMap.Data = map[string]string{"config.json": string(data)}
		if err := r.Update(ctx, &configMap); err != nil {
			log.Error(err, "failed to update ConfigMap")
			return ctrl.Result{}, err
		}
		log.Info("updated config", "gateway", gateway.GetName())
	}

	var parentStatuses []gatewayv1.RouteParentStatus
	for _, ps := range route.Status.Parents {
		if ps.ControllerName != gatewayv1.GatewayController(controllerName) {
			parentStatuses = append(parentStatuses, ps)
		}
	}
	for _, parentRef := range route.Spec.ParentRefs {
		if !isMyGateway(parentRef, route.Namespace, myGateways) {
			continue
		}
		parentStatuses = append(parentStatuses, gatewayv1.RouteParentStatus{
			ParentRef:      parentRef,
			ControllerName: gatewayv1.GatewayController(controllerName),
			Conditions: []metav1.Condition{
				{
					Type:               string(gatewayv1.RouteConditionAccepted),
					Status:             metav1.ConditionTrue,
					Reason:             string(gatewayv1.RouteReasonAccepted),
					Message:            "Route accepted",
					ObservedGeneration: route.Generation,
					LastTransitionTime: metav1.Now(),
				},
				{
					Type:               string(gatewayv1.RouteConditionResolvedRefs),
					Status:             metav1.ConditionTrue,
					Reason:             string(gatewayv1.RouteReasonResolvedRefs),
					Message:            "All references resolved",
					ObservedGeneration: route.Generation,
					LastTransitionTime: metav1.Now(),
				},
			},
		})
	}
	route.Status.Parents = parentStatuses
	if err := r.Status().Update(ctx, &route); err != nil {
		log.Error(err, "failed to update HTTPRoute status")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func buildConfig(gatewayName, gatewayNamespace string, routes gatewayv1.HTTPRouteList) *config.Config {
	var cfg config.Config

	for _, httpRoute := range routes.Items {
		if !routeTargetsGateway(httpRoute, gatewayName, gatewayNamespace) {
			continue
		}

		var route config.Route
		for _, hostname := range httpRoute.Spec.Hostnames {
			route.Hostnames = append(route.Hostnames, string(hostname))
		}

		for _, rule := range httpRoute.Spec.Rules {
			var cfgRule config.Rule

			for _, match := range rule.Matches {
				var cfgMatch config.Match
				if match.Path != nil {
					cfgMatch.Path = &config.PathMatch{
						Type:  string(*match.Path.Type),
						Value: *match.Path.Value,
					}
				}
				if match.Method != nil {
					cfgMatch.Method = string(*match.Method)
				}
				cfgRule.Matches = append(cfgRule.Matches, cfgMatch)
			}

			for _, backend := range rule.BackendRefs {
				ns := httpRoute.Namespace
				if backend.Namespace != nil {
					ns = string(*backend.Namespace)
				}
				port := 0
				if backend.Port != nil {
					port = int(*backend.Port)
				}
				cfgRule.BackendRefs = append(cfgRule.BackendRefs, config.BackendRef{
					Name:      string(backend.Name),
					Namespace: ns,
					Port:      port,
				})
			}

			route.Rules = append(route.Rules, cfgRule)
		}

		cfg.Routes = append(cfg.Routes, route)
	}

	return &cfg
}

func isMyGateway(ref gatewayv1.ParentReference, routeNamespace string, gateways []gatewayv1.Gateway) bool {
	ns := routeNamespace
	if ref.Namespace != nil {
		ns = string(*ref.Namespace)
	}
	for _, gw := range gateways {
		if gw.Name == string(ref.Name) && gw.Namespace == ns {
			return true
		}
	}
	return false
}

func routeTargetsGateway(route gatewayv1.HTTPRoute, gatewayName, gatewayNamespace string) bool {
	for _, parentRef := range route.Spec.ParentRefs {
		if string(parentRef.Name) != gatewayName {
			continue
		}
		ns := route.Namespace
		if parentRef.Namespace != nil {
			ns = string(*parentRef.Namespace)
		}
		if ns == gatewayNamespace {
			return true
		}
	}
	return false
}
